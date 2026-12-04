package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// APIError is a non-2xx response. Dokploy (tRPC) errors look like
// {"message": "...", "code": "NOT_FOUND", "data": {"code": "...", "httpStatus": 404, "zodError": ...}}.
type APIError struct {
	Procedure  string
	StatusCode int
	Code       string
	Message    string
	Body       string
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = strings.TrimSpace(e.Body)
	}
	if msg == "" {
		msg = http.StatusText(e.StatusCode)
	}
	if e.Code != "" {
		return fmt.Sprintf("%s: %s (HTTP %d, %s)", e.Procedure, msg, e.StatusCode, e.Code)
	}
	return fmt.Sprintf("%s: %s (HTTP %d)", e.Procedure, msg, e.StatusCode)
}

type errorEnvelope struct {
	Message string `json:"message"`
	Code    string `json:"code"`
	Data    struct {
		Code       string `json:"code"`
		HTTPStatus int    `json:"httpStatus"`
	} `json:"data"`
}

func parseAPIError(procedure string, status int, raw []byte) *APIError {
	e := &APIError{Procedure: procedure, StatusCode: status}
	var env errorEnvelope
	if err := json.Unmarshal(raw, &env); err == nil && (env.Message != "" || env.Code != "") {
		e.Message = humanizeMessage(env.Message)
		e.Code = env.Code
		if e.Code == "" {
			e.Code = env.Data.Code
		}
		if env.Data.HTTPStatus != 0 {
			e.StatusCode = env.Data.HTTPStatus
		}
		return e
	}
	body := string(raw)
	if len(body) > 512 {
		body = body[:512] + "..."
	}
	e.Body = body
	return e
}

// Zod validation errors arrive as a JSON-encoded issue list in message.
func humanizeMessage(msg string) string {
	trimmed := strings.TrimSpace(msg)
	if !strings.HasPrefix(trimmed, "[") {
		return msg
	}
	var issues []struct {
		Path    []any  `json:"path"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(trimmed), &issues); err != nil || len(issues) == 0 {
		return msg
	}
	parts := make([]string, 0, len(issues))
	for _, is := range issues {
		p := make([]string, 0, len(is.Path))
		for _, seg := range is.Path {
			p = append(p, fmt.Sprint(seg))
		}
		if len(p) > 0 {
			parts = append(parts, strings.Join(p, ".")+": "+is.Message)
		} else {
			parts = append(parts, is.Message)
		}
	}
	return "invalid input: " + strings.Join(parts, "; ")
}

// IsNotFound reports whether err means the object does not exist.
func IsNotFound(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.StatusCode == http.StatusNotFound || apiErr.Code == "NOT_FOUND" {
		return true
	}
	// Dokploy releases before the IaC API changes wrap every port.one error,
	// a missing port included, as this BAD_REQUEST.
	return apiErr.StatusCode == http.StatusBadRequest && apiErr.Procedure == "port.one" && apiErr.Message == "Port not found"
}

func StatusCode(err error) int {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode
	}
	return 0
}
