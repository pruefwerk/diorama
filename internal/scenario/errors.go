package scenario

import (
	"fmt"
	"strings"
)

const (
	CodeRequiredField       = "DIO_REQUIRED_FIELD"
	CodeInvalidDuration     = "DIO_INVALID_DURATION"
	CodeDuplicateID         = "DIO_DUPLICATE_ID"
	CodeUnknownReference    = "DIO_UNKNOWN_REFERENCE"
	CodeUnsupportedProtocol = "DIO_UNSUPPORTED_PROTOCOL"
	CodeInvalidValue        = "DIO_INVALID_VALUE"
)

type Diagnostic struct {
	Path    string
	Code    string
	Message string
}

type Diagnostics []Diagnostic

func (d Diagnostics) HasErrors() bool {
	return len(d) > 0
}

func (d Diagnostics) Error() string {
	if len(d) == 0 {
		return ""
	}
	lines := make([]string, 0, len(d))
	for _, diagnostic := range d {
		lines = append(lines, fmt.Sprintf("%s: %s", diagnostic.Path, diagnostic.Message))
	}
	return strings.Join(lines, "\n")
}

func diag(path string, code string, message string) Diagnostic {
	return Diagnostic{Path: path, Code: code, Message: message}
}
