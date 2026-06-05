package templatefuncs

import (
	"encoding/json"
	"text/template"
)

func FuncMap() template.FuncMap {
	return template.FuncMap{
		"json": JSON,
	}
}

func JSON(v any) (string, error) {
	encoded, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
