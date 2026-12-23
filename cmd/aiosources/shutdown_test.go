package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestLongDownloadLeavesTimeToFinishTheShutdown(t *testing.T) {
	for _, test := range []struct {
		name     string
		response time.Duration
		finished bool
	}{
		{"short response", 50 * time.Millisecond, true},
		{"relayed download", time.Hour, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			started, ended := make(chan struct{}), make(chan bool, 1)
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_ = http.NewResponseController(w).Flush()
				close(started)
				select {
				case <-time.After(test.response):
					ended <- true
				case <-r.Context().Done():
					ended <- false
				}
			})}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			serving := make(chan error, 1)
			go func() { serving <- server.Serve(listener) }()
			response, err := http.Get("http://" + listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = response.Body.Close() }()
			<-started
			shutdown, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := stopHTTP(shutdown, server, 300*time.Millisecond); err != nil {
				t.Fatal("a normal stop was reported as a failure", err)
			}
			if shutdown.Err() != nil {
				t.Fatal("the response used the time reserved for the other services")
			}
			if finished := <-ended; finished != test.finished {
				t.Fatal("unexpected end of the response", finished)
			}
			if err := <-serving; !errors.Is(err, http.ErrServerClosed) {
				t.Fatal("the server kept running", err)
			}
		})
	}
}
