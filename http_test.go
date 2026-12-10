package main

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStatusRecorderFlushesSSEBeforeHandlerReturns(t *testing.T) {
	release := make(chan struct{})
	gate := release
	flushed := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		rec.Header().Set("Content-Type", "text/event-stream")
		rec.WriteHeader(http.StatusAccepted)
		_, _ = fmt.Fprint(rec, "data: first\n\n")
		flushed <- http.NewResponseController(rec).Flush()
		<-gate
		_, _ = fmt.Fprint(rec, "data: second\n\n")
	}))
	defer func() {
		if release != nil {
			close(release)
		}
		server.Close()
	}()

	type firstEvent struct {
		line string
		code int
		err  error
	}
	first := make(chan firstEvent, 1)
	rest := make(chan string, 1)
	client := server.Client()
	client.Timeout = 5 * time.Second
	go func() {
		response, err := client.Get(server.URL)
		if err != nil {
			first <- firstEvent{err: err}
			return
		}
		defer response.Body.Close()
		reader := bufio.NewReader(response.Body)
		line, err := reader.ReadString('\n')
		first <- firstEvent{line: line, code: response.StatusCode, err: err}
		body, _ := io.ReadAll(reader)
		rest <- string(body)
	}()

	select {
	case err := <-flushed:
		if err != nil {
			t.Fatalf("flush through status recorder: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not reach flush")
	}
	select {
	case got := <-first:
		if got.err != nil || got.line != "data: first\n" || got.code != http.StatusAccepted {
			t.Fatalf("first event before releasing handler: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first event did not arrive while the handler was blocked")
	}

	close(release)
	release = nil
	select {
	case got := <-rest:
		if got != "\ndata: second\n\n" {
			t.Fatalf("remainder after releasing handler: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second event did not arrive")
	}
}
