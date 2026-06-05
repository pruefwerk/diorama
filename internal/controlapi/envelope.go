package controlapi

type ResponseEnvelope struct {
	Status string    `json:"status"`
	Items  any       `json:"items"`
	Error  *APIError `json:"error"`
}

type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
