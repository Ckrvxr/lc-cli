package login

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendRejectsNonSuccessHTTPStatuses(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				fmt.Fprint(w, `{"code":200}`)
			}))
			defer srv.Close()
			c, _ := New()
			for _, decode := range []bool{false, true} {
				req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
				var out any
				if decode {
					out = &struct {
						Code int `json:"code"`
					}{}
				}
				err := c.send(req, out)
				if err == nil || !strings.Contains(err.Error(), fmt.Sprint(status)) {
					t.Errorf("decode=%v: expected HTTP %d error, got %v", decode, status, err)
				}
			}
		})
	}
}

func TestVerifyRequiresExplicitSuccessCode(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		success    bool
	}{
		{"200", `{"code":200}`, true},
		{"zero", `{"code":0}`, true},
		{"missing", `{}`, false},
		{"null", `{"code":null}`, false},
		{"failure", `{"code":401}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tc.body) }))
			defer srv.Close()
			old := userInfoURL
			userInfoURL = srv.URL
			defer func() { userInfoURL = old }()
			c, _ := New()
			err := c.verify(context.Background())
			if (err == nil) != tc.success {
				t.Errorf("verify: success=%v, error=%v", tc.success, err)
			}
		})
	}
}

func TestWaitReportsPersistentPollingError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	oldBase, oldInterval := baseURL, pollInterval
	baseURL, pollInterval = srv.URL, time.Millisecond
	defer func() { baseURL, pollInterval = oldBase, oldInterval }()
	c, _ := New()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, _, err := c.Wait(ctx, "token", time.Second, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("expected persistent HTTP 503 error, got %v", err)
	}
}

func TestWaitRecoversAfterTransientPollingError(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"status":"SUCCESS"}}`)
	}))
	defer srv.Close()
	oldBase, oldInterval := baseURL, pollInterval
	baseURL, pollInterval = srv.URL, time.Millisecond
	defer func() { baseURL, pollInterval = oldBase, oldInterval }()
	c, _ := New()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	status, _, err := c.Wait(ctx, "token", time.Second, nil, nil)
	if err != nil || status != StatusSuccess {
		t.Fatalf("status=%q err=%v", status, err)
	}
}

func TestWaitCancellationPreservesContextError(t *testing.T) {
	c, _ := New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := c.Wait(ctx, "token", time.Second, nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
