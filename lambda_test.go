package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// fakeCloud serves the SSM, S3 and Arduino IoT calls issued by the lambda.
type fakeCloud struct {
	params       map[string]string
	things       []string
	brokenThings map[string]bool
	uploads      []string
}

func (f *fakeCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Header.Get("X-Amz-Target") == "AmazonSSM.GetParameter":
		var in struct{ Name string }
		_ = json.Unmarshal(body, &in)
		value, ok := f.params[path.Base(in.Name)]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"__type":"ParameterNotFound"}`)
			return
		}
		fmt.Fprintf(w, `{"Parameter":{"Name":%q,"Value":%q}}`, in.Name, value)
	case r.URL.Path == "/iot/v1/clients/token":
		fmt.Fprint(w, `{"access_token":"x","token_type":"Bearer","expires_in":300}`)
	case r.URL.Path == "/iot/v2/things":
		things := make([]string, 0, len(f.things))
		for _, id := range f.things {
			things = append(things, fmt.Sprintf(`{"id":%q,"name":%q,"properties":[{"id":"prop-%s","name":"temperature","type":"FLOAT"}]}`, id, id, id))
		}
		fmt.Fprintf(w, "[%s]", strings.Join(things, ","))
	case r.URL.Path == "/iot/v2/series/batch_query":
		var in struct{ Requests []struct{ Q string } }
		_ = json.Unmarshal(body, &in)
		id := strings.TrimPrefix(in.Requests[0].Q, "thing.")
		if f.brokenThings[id] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"responses":[{"query":"property.prop-%s","count_values":1,"times":["2026-01-01T00:00:00Z"],"values":[21.5]}]}`, id)
	case r.Method == http.MethodPut:
		f.uploads = append(f.uploads, string(body))
	}
}

func TestHandleRequest(t *testing.T) {
	tests := map[string]struct {
		missingParam string
		brokenThings map[string]bool
		wantErr      string
		wantUpload   []string
	}{
		"all things exported":     {wantUpload: []string{"prop-t1", "prop-t2"}},
		"partial data uploaded":   {brokenThings: map[string]bool{"t1": true}, wantErr: "data export failed for 1 of 2 things", wantUpload: []string{"prop-t2"}},
		"no data, nothing stored": {brokenThings: map[string]bool{"t1": true, "t2": true}, wantErr: "data export failed for 2 of 2 things"},
		"missing resolution":      {missingParam: "samples-resolution", wantErr: "ParameterNotFound"},
		"missing bucket":          {missingParam: "destination-bucket", wantErr: "destination S3 bucket is required"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cloud := &fakeCloud{
				params: map[string]string{
					"api-key":            "key",
					"api-secret":         "secret",
					"destination-bucket": "bucket",
					"samples-resolution": "5 minutes",
					// The csv file name depends on the time window: keep it different from other packages tests
					"scheduling": "15 minutes",
				},
				things:       []string{"t1", "t2"},
				brokenThings: tt.brokenThings,
			}
			delete(cloud.params, tt.missingParam)
			srv := httptest.NewServer(cloud)
			defer srv.Close()

			for k, v := range map[string]string{
				"STACK_NAME":                  "stack",
				"DEV":                         "",
				"IOT_API_URL":                 srv.URL,
				"AWS_ENDPOINT_URL":            srv.URL,
				"AWS_REGION":                  "eu-west-1",
				"AWS_ACCESS_KEY_ID":           "fake",
				"AWS_SECRET_ACCESS_KEY":       "fake",
				"AWS_PROFILE":                 "",
				"AWS_CONFIG_FILE":             "/nonexistent",
				"AWS_SHARED_CREDENTIALS_FILE": "/nonexistent",
			} {
				t.Setenv(k, v)
			}

			_, err := HandleRequest(context.Background(), &AWSS3ImportTrigger{})
			if tt.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tt.wantErr)
			}
			if len(tt.wantUpload) == 0 {
				assert.Empty(t, cloud.uploads)
				return
			}
			if assert.Len(t, cloud.uploads, 1) {
				for _, want := range tt.wantUpload {
					assert.Contains(t, cloud.uploads[0], want)
				}
			}
		})
	}
}
