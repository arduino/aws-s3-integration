package iot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrorDetail(t *testing.T) {
	tests := map[string]struct {
		body     string
		expected string
	}{
		"with detail": {body: `{"detail":"invalid tag"}`, expected: "retrieving things, 400 Bad Request: invalid tag"},
		"no detail":   {body: `{"code":"bad"}`, expected: "retrieving things, 400 Bad Request"},
		"empty body":  {body: "", expected: "retrieving things, 400 Bad Request"},
		"not json":    {body: `<html>`, expected: "retrieving things, 400 Bad Request"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/iot/v1/clients/token" {
					_, _ = w.Write([]byte(`{"access_token":"x","token_type":"Bearer","expires_in":300}`))
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			t.Setenv("IOT_API_URL", srv.URL)

			cl, err := NewClient("key", "secret", "")
			assert.NoError(t, err)
			_, err = cl.ThingList(context.Background(), nil, nil, true, nil)
			assert.EqualError(t, err, tt.expected)
		})
	}
}
