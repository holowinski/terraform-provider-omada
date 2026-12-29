// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestCreateMDNS checks the body sent for each rule type: only that type's
// block.
func TestCreateMDNS(t *testing.T) {
	cases := []struct {
		name     string
		in       MDNSInput
		wantBody string
	}{
		{
			name: "ap",
			in: MDNSInput{Name: "tv", Status: true, Type: MDNSTypeAP,
				AP: &MDNSAPCfg{ProfileIDs: []string{"buildIn-1"}, ServiceVlan: "40", ClientVlan: "10"}},
			wantBody: `{"name":"tv","status":true,"type":0,"ap":{"profileIds":["buildIn-1"],"serviceVlan":"40","clientVlan":"10"}}`,
		},
		{
			name: "gateway",
			in: MDNSInput{Name: "tv", Status: true, Type: MDNSTypeGateway,
				Gateway: &MDNSGatewayCfg{ProfileIDs: []string{"buildIn-1"}, ServiceNetworks: []string{"net-iot"}, ClientNetworks: []string{"net-main"}}},
			wantBody: `{"name":"tv","status":true,"type":1,"osg":{"profileIds":["buildIn-1"],"serviceNetworks":["net-iot"],"clientNetworks":["net-main"]}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body string
			mux := http.NewServeMux()
			mux.HandleFunc("/api/info", func(w http.ResponseWriter, _ *http.Request) {
				writeEnvelope(w, 0, "", map[string]any{"omadacId": "abc123"})
			})
			mux.HandleFunc("/abc123/api/v2/login", func(w http.ResponseWriter, _ *http.Request) {
				writeEnvelope(w, 0, "", map[string]any{"token": "tok-xyz"})
			})
			mux.HandleFunc("/abc123/api/v2/sites/site-1/setting/service/mdns", func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					b, _ := io.ReadAll(r.Body)
					body = string(b)
					writeEnvelope(w, 0, "", nil)
					return
				}
				writeEnvelope(w, 0, "", map[string]any{"totalRows": 1, "data": []map[string]any{
					{"id": "rule-1", "name": "tv", "status": true, "type": tc.in.Type},
				}})
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			c, err := NewClient(context.Background(), srv.URL, "admin", "secret", true)
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.CreateMDNS(context.Background(), "site-1", &tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != "rule-1" {
				t.Errorf("created rule = %q, want rule-1", got.ID)
			}
			if !sameJSON(t, body, tc.wantBody) {
				t.Errorf("body = %s\nwant  %s", body, tc.wantBody)
			}
		})
	}
}

func sameJSON(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatalf("invalid JSON %q: %v", a, err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatalf("invalid JSON %q: %v", b, err)
	}
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return string(ax) == string(by)
}
