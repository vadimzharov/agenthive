package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/ahcliversion"
)

func TestRunVersionReportsIndependentCLIVersion(t *testing.T) {
	for _, tc := range []struct {
		name        string
		body        string
		wantCLI     string
		wantWarn    bool
		wantJSONCLI bool
	}{
		{name: "older server without CLI field", body: `{"version":"v0.10.7"}`},
		{name: "server ships same CLI", body: `{"version":"v0.10.8","cliVersion":"1.2.0"}`, wantCLI: "1.2.0", wantJSONCLI: true},
		{name: "server ships newer CLI", body: `{"version":"v0.10.8","cliVersion":"1.3.0"}`, wantCLI: "1.3.0", wantWarn: true, wantJSONCLI: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			oldOut, oldErr := os.Stdout, os.Stderr
			outR, outW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			errR, errW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			os.Stdout, os.Stderr = outW, errW
			code := runVersion(true, srv.URL, "", "")
			_ = outW.Close()
			_ = errW.Close()
			os.Stdout, os.Stderr = oldOut, oldErr
			out, _ := io.ReadAll(outR)
			errOut, _ := io.ReadAll(errR)
			_ = outR.Close()
			_ = errR.Close()
			if code != 0 {
				t.Fatalf("runVersion returned %d", code)
			}
			if !strings.Contains(string(out), `"clientVersion":"`+ahcliversion.Version+`"`) {
				t.Errorf("JSON missing client CLI version: %s", out)
			}
			if tc.wantJSONCLI != strings.Contains(string(out), `"serverCliVersion":"`+tc.wantCLI+`"`) {
				t.Errorf("unexpected server CLI field: %s", out)
			}
			if got := strings.Contains(string(errOut), "warning:"); got != tc.wantWarn {
				t.Errorf("warning = %v, want %v: %s", got, tc.wantWarn, errOut)
			}
		})
	}
}
