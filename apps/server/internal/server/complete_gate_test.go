package server

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCompleteGate(t *testing.T) {
	const slots = 2
	entered := make(chan struct{}, slots)
	release := make(chan struct{})
	h := completeGate(slots, 200*time.Millisecond, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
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
	if !resp.Close {
		t.Fatal("expected Connection: close on 503 SERVER_BUSY")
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

func rawComplete(t *testing.T, addr string, declared, sent int) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_, err = c.Write([]byte("POST / HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: " +
		strconv.Itoa(declared) + "\r\n\r\n" + strings.Repeat("x", sent)))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func statusOf(t *testing.T, c net.Conn) int {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestCompleteGateStalledBodyFreesSlot(t *testing.T) {
	admitted := make(chan struct{}, 2)
	h := completeGate(1, 3*time.Second, 200*time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		admitted <- struct{}{}
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	srv := httptest.NewServer(h)
	defer srv.Close()

	stalled := rawComplete(t, srv.Listener.Addr().String(), 1000, 10)
	defer stalled.Close()
	<-admitted // the stalled request holds the only slot, deadline set
	second := rawComplete(t, srv.Listener.Addr().String(), 5, 5)
	if got := statusOf(t, second); got != http.StatusOK {
		t.Fatalf("second complete status = %d, want 200 (stalled body held the slot)", got)
	}
}

func TestCompleteGateKeepsContextAfterBodyRead(t *testing.T) {
	for _, size := range []int{0, 5} {
		t.Run(strconv.Itoa(size)+" byte body", func(t *testing.T) {
			completeGateKeepsContext(t, size)
		})
	}
}

func completeGateKeepsContext(t *testing.T, size int) {
	const readTimeout = 200 * time.Millisecond
	h := completeGate(1, time.Second, readTimeout)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Errorf("read body: %v", err)
		}
		time.Sleep(3 * readTimeout)
		if err := r.Context().Err(); err != nil {
			t.Errorf("request context canceled after body EOF: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	srv := httptest.NewServer(h)
	defer srv.Close()

	c := rawComplete(t, srv.Listener.Addr().String(), size, size)
	if got := statusOf(t, c); got != http.StatusOK {
		t.Fatalf("status = %d, want 200", got)
	}
}
