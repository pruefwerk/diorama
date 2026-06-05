package device

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"diorama/internal/config"
)

func TestParsePayloadEntriesAppliesStreamRules(t *testing.T) {
	tests := []struct {
		name     string
		encoding string
		raw      string
		want     [][]byte
	}{
		{
			name:     "hex trims lines and removes internal whitespace",
			encoding: "hex",
			raw:      "\n  00 01\t02  \n\n0A\n",
			want:     [][]byte{{0x00, 0x01, 0x02}, {0x0a}},
		},
		{
			name:     "jsonl trims and preserves compact json values",
			encoding: "jsonl",
			raw:      "  {\"value\":1}  \n\n[true]\n",
			want:     [][]byte{[]byte(`{"value":1}`), []byte(`[true]`)},
		},
		{
			name:     "text trims non-empty lines into utf8 bytes",
			encoding: "text",
			raw:      "  alpha  \n\n beta\n",
			want:     [][]byte{[]byte("alpha"), []byte("beta")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePayloadEntries(tt.encoding, tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("entries len = %d, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if !bytes.Equal(got[i].Bytes, tt.want[i]) {
					t.Fatalf("entry %d = %q, want %q", i, got[i].Bytes, tt.want[i])
				}
				if got[i].Encoding != tt.encoding {
					t.Fatalf("entry %d encoding = %q, want %q", i, got[i].Encoding, tt.encoding)
				}
			}
		})
	}
}

func TestParsePayloadEntriesRejectsInvalidEntries(t *testing.T) {
	tests := []struct {
		name     string
		encoding string
		raw      string
	}{
		{name: "hex", encoding: "hex", raw: "not-hex"},
		{name: "jsonl", encoding: "jsonl", raw: `{"unterminated":`},
		{name: "unknown encoding", encoding: "binary", raw: "00"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParsePayloadEntries(tt.encoding, tt.raw); err == nil {
				t.Fatal("ParsePayloadEntries() error = nil, want error")
			}
		})
	}
}

func TestPayloadStreamModes(t *testing.T) {
	tests := []struct {
		name      string
		mode      StreamMode
		readCount int
		wantOK    []bool
		wantBytes [][]byte
		wantIndex []int
	}{
		{
			name:      "loop",
			mode:      StreamLoop,
			readCount: 4,
			wantOK:    []bool{true, true, true, true},
			wantBytes: [][]byte{[]byte("a"), []byte("b"), []byte("a"), []byte("b")},
			wantIndex: []int{0, 1, 0, 1},
		},
		{
			name:      "once",
			mode:      StreamOnce,
			readCount: 3,
			wantOK:    []bool{true, true, false},
			wantBytes: [][]byte{[]byte("a"), []byte("b"), nil},
			wantIndex: []int{0, 1, 0},
		},
		{
			name:      "last",
			mode:      StreamLast,
			readCount: 4,
			wantOK:    []bool{true, true, true, true},
			wantBytes: [][]byte{[]byte("a"), []byte("b"), []byte("b"), []byte("b")},
			wantIndex: []int{0, 1, 1, 1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stream := &PayloadStream{
				entries: []Payload{{Bytes: []byte("a")}, {Bytes: []byte("b")}},
				mode:    tt.mode,
			}

			for i := 0; i < tt.readCount; i++ {
				got, ok := stream.Next()
				if ok != tt.wantOK[i] {
					t.Fatalf("read %d ok = %v, want %v", i, ok, tt.wantOK[i])
				}
				if ok && (!bytes.Equal(got.Bytes, tt.wantBytes[i]) || got.Index != tt.wantIndex[i]) {
					t.Fatalf("read %d = bytes %q index %d, want bytes %q index %d", i, got.Bytes, got.Index, tt.wantBytes[i], tt.wantIndex[i])
				}
			}

			stream.Reset()
			got, ok := stream.Next()
			if !ok || !bytes.Equal(got.Bytes, []byte("a")) || got.Index != 0 {
				t.Fatalf("after reset = bytes %q index %d ok %v, want first entry", got.Bytes, got.Index, ok)
			}
		})
	}
}

func TestBuildPayloadStreamRejectsUnsafeContentRef(t *testing.T) {
	tests := []struct {
		name string
		ref  string
	}{
		{name: "absolute", ref: "/tmp/payloads.hex"},
		{name: "parent", ref: "../payloads.hex"},
		{name: "escaped parent", ref: "payloads/../../outside.hex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := BuildPayloadStream(config.StreamSpec{
				Encoding:   "hex",
				Mode:       "loop",
				ContentRef: tt.ref,
			}, t.TempDir())
			if !errors.Is(err, ErrInvalidContentRef) {
				t.Fatalf("BuildPayloadStream() error = %v, want %v", err, ErrInvalidContentRef)
			}
		})
	}
}

func TestBuildPayloadStreamRejectsContentRefSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink behavior requires platform-specific privileges on Windows")
	}
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "payloads.hex")
	if err := os.WriteFile(outsideFile, []byte("00\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "payloads.hex")); err != nil {
		t.Fatal(err)
	}

	_, err := BuildPayloadStream(config.StreamSpec{
		Encoding:   "hex",
		Mode:       "loop",
		ContentRef: "payloads.hex",
	}, root)
	if !errors.Is(err, ErrInvalidContentRef) {
		t.Fatalf("BuildPayloadStream() error = %v, want %v", err, ErrInvalidContentRef)
	}
}
