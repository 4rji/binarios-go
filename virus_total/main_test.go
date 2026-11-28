package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLookup(t *testing.T) {
	const ip = "2001:db8::1"
	const zero = `{"data":{"attributes":{"last_analysis_stats":{"malicious":0,"suspicious":0}}}}`
	const detected = `{"data":{"attributes":{"last_analysis_stats":{"malicious":3,"suspicious":1}}}}`
	for _, mode := range []string{"vt", "geo", "curl"} {
		for _, tc := range []struct {
			name                string
			status              int
			body, want, wantErr string
		}{
			{"detections", 200, detected, "3 maliciosos / 1 sospechosos", ""},
			{"clean", 200, zero, "0 maliciosos / 0 sospechosos", ""},
			{"quota", 429, "{}", "", "HTTP 429"},
			{"unauthorized", 401, "{}", "", "HTTP 401"},
			{"missing", 200, "{}", "", "incomplete"},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				if mode == "curl" {
					if _, err := exec.LookPath("curl"); err != nil {
						t.Skip("curl unavailable")
					}
				}
				var geoCalls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/vt/" + ip:
						if r.Header.Get("x-apikey") != "test-key" {
							t.Error("missing VirusTotal key")
						}
						w.WriteHeader(tc.status)
						fmt.Fprint(w, tc.body)
					case "/geo/" + ip:
						geoCalls.Add(1)
						if r.Header.Get("x-apikey") != "" {
							t.Error("unexpected key on geolocation request")
						}
						fmt.Fprint(w, `{"status":"success","city":"Madrid","country":"Spain"}`)
					default:
						http.NotFound(w, r)
					}
				}))
				defer server.Close()
				c := checker{client: server.Client(), mode: mode, key: "test-key", vtBase: server.URL + "/vt/", geoBase: server.URL + "/geo/"}
				got, err := c.lookup(ip)
				want := ip + " → " + tc.want
				var wantGeo int32
				if tc.wantErr != "" {
					want = ""
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Errorf("error = %v, want %q", err, tc.wantErr)
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					if mode == "geo" {
						wantGeo = 1
						want += " → Madrid, Spain"
					}
				}
				if got != want || geoCalls.Load() != wantGeo {
					t.Errorf("got %q (%d geo requests), want %q (%d)", got, geoCalls.Load(), want, wantGeo)
				}
			})
		}
	}
}
