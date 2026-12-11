package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orivstelq/aislecourse"
)

func TestAPIWorkflowsAndLoopbackGuards(t *testing.T) {
	host := "127.0.0.1:8040"
	handler, err := newHandler(host)
	if err != nil {
		t.Fatal(err)
	}
	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest("GET", "http://"+host+"/api/scenario", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("sample status %d: %s", get.Code, get.Body)
	}
	sample, err := aislecourse.Decode(bytes.NewReader(get.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	post := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "http://"+host+"/api/plan", bytes.NewReader(get.Body.Bytes()))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://"+host)
	handler.ServeHTTP(post, request)
	var result aislecourse.Result
	if post.Code != http.StatusOK || json.Unmarshal(post.Body.Bytes(), &result) != nil || result.Status != aislecourse.Solved {
		t.Fatalf("planning status %d: %s", post.Code, post.Body)
	}
	if err := aislecourse.Verify(sample, result); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name, url, origin, contentType, data string
		want                                 int
	}{
		{"foreign host", "http://other.example/api/plan", "", "application/json", "{}", 403},
		{"foreign origin", "http://" + host + "/api/plan", "https://other.example", "application/json", "{}", 403},
		{"wrong media type", "http://" + host + "/api/plan", "", "text/plain", "{}", 415},
		{"malformed scenario", "http://" + host + "/api/plan", "", "application/json", "{}", 400},
		{"oversized body", "http://" + host + "/api/plan", "", "application/json",
			strings.Repeat(" ", aislecourse.MaxScenarioBytes+8), 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", tc.url, strings.NewReader(tc.data))
			req.Header.Set("Content-Type", tc.contentType)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			handler.ServeHTTP(rec, req)
			var body map[string]string
			if rec.Code != tc.want || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body["error"] == "" {
				t.Fatalf("expected %d JSON error, got %d %s", tc.want, rec.Code, rec.Body)
			}
		})
	}
}

func TestCLIPlanningStatuses(t *testing.T) {
	for _, tc := range []struct {
		flags  []string
		exit   int
		status aislecourse.Status
	}{
		{nil, 0, aislecourse.Solved},
		{[]string{"-states", "1"}, 3, aislecourse.BudgetExhausted},
	} {
		var out, stderr bytes.Buffer
		args := append(append([]string{"plan"}, tc.flags...), "@sample")
		code, err := run(args, strings.NewReader(""), &out, &stderr)
		var report aislecourse.Result
		if err != nil || code != tc.exit || json.Unmarshal(out.Bytes(), &report) != nil || report.Status != tc.status {
			t.Fatalf("CLI exit %d, report %s, error %v", code, &out, err)
		}
	}
}
