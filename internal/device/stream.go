package device

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"diorama/internal/config"
	"diorama/internal/configpath"
)

var ErrEmptyStream = errors.New("stream contains no payload entries")
var ErrInvalidContentRef = errors.New("invalid stream contentRef")

type StreamMode string

const (
	StreamLoop StreamMode = "loop"
	StreamOnce StreamMode = "once"
	StreamLast StreamMode = "last"
)

type Payload struct {
	Bytes    []byte
	Encoding string
	Source   string
	Index    int
}

type PayloadStream struct {
	entries []Payload
	mode    StreamMode
	index   int
}

func BuildPayloadStream(spec config.StreamSpec, configRoot string) (*PayloadStream, error) {
	raw, err := loadStreamContent(spec, configRoot)
	if err != nil {
		return nil, err
	}
	entries, err := ParsePayloadEntries(spec.Encoding, raw)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, ErrEmptyStream
	}
	return &PayloadStream{entries: entries, mode: StreamMode(spec.Mode)}, nil
}

func loadStreamContent(spec config.StreamSpec, root string) (string, error) {
	if spec.ContentRef != "" {
		path, err := configpath.ResolveContentRef(root, spec.ContentRef)
		if errors.Is(err, configpath.ErrContentRefOutsideRoot) {
			return "", ErrInvalidContentRef
		}
		if err != nil {
			return "", err
		}
		b, err := os.ReadFile(path)
		return string(b), err
	}
	return spec.Content, nil
}

func ParsePayloadEntries(encoding string, raw string) ([]Payload, error) {
	lines := strings.Split(raw, "\n")
	out := make([]Payload, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		payload, err := parsePayloadEntry(encoding, line)
		if err != nil {
			return nil, err
		}
		payload.Encoding = encoding
		out = append(out, payload)
	}
	return out, nil
}

func parsePayloadEntry(encoding string, line string) (Payload, error) {
	switch encoding {
	case "hex":
		b, err := hex.DecodeString(removeWhitespace(line))
		return Payload{Bytes: b}, err
	case "jsonl":
		if !json.Valid([]byte(line)) {
			return Payload{}, errors.New("invalid jsonl stream entry")
		}
		return Payload{Bytes: []byte(line)}, nil
	case "text":
		return Payload{Bytes: []byte(line)}, nil
	default:
		return Payload{}, errors.New("unsupported stream encoding")
	}
}

func (s *PayloadStream) Next() (Payload, bool) {
	switch s.mode {
	case StreamLoop:
		p := s.entries[s.index]
		p.Index = s.index
		s.index = (s.index + 1) % len(s.entries)
		return p, true
	case StreamOnce:
		if s.index >= len(s.entries) {
			return Payload{}, false
		}
		p := s.entries[s.index]
		p.Index = s.index
		s.index++
		return p, true
	case StreamLast:
		if s.index < len(s.entries) {
			p := s.entries[s.index]
			p.Index = s.index
			s.index++
			return p, true
		}
		p := s.entries[len(s.entries)-1]
		p.Index = len(s.entries) - 1
		return p, true
	default:
		return Payload{}, false
	}
}

func (s *PayloadStream) Reset() {
	s.index = 0
}

func removeWhitespace(v string) string {
	return strings.Join(strings.Fields(v), "")
}
