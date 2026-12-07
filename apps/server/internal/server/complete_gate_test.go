package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestCompleteGate(t *testing.T) {
	const slots = 2
	entered := make(chan struct{}, slots)
	release := make(chan struct{})
	h := completeGate(slots, 200*time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	srv := httptest.NewServer(h)
	defer srv.Close()
	// Runs before srv.Close, so a failed assertion frees the held handlers instead of hanging.
	releaseHeld := sync.OnceFunc(func() { close(release) })
	defer releaseHeld()

	post := func(size int) (*http.Response, error) {
		return http.Post(srv.URL, "application/json", bytes.NewReader(bytes.Repeat([]byte("x"), size)))
	}

	done := make(chan int, slots)
	for range slots {
		go func() {
			resp, err := post(10)
			if err != nil {
				done <- -1
				return
			}
			resp.Body.Close()
			done <- resp.StatusCode
		}()
	}
	for range slots {
		<-entered
	}

	resp, err := post(2 << 20)
	if err != nil {
		t.Fatalf("saturated request got transport error instead of 503: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}

	releaseHeld()
	for range slots {
		if got := <-done; got != http.StatusOK {
			t.Fatalf("held request status = %d, want 200", got)
		}
	}

	resp, err = post(10)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("after release status = %d, want 200 (slot not freed)", resp.StatusCode)
	}
}
