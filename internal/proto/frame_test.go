package proto

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// pair returns a client and server codec joined by a real websocket.
func pair(t *testing.T) (client, server *Codec) {
	t.Helper()
	srvCh := make(chan *websocket.Conn, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		srvCh <- c
		<-r.Context().Done()
	}))
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cc, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sc := <-srvCh
	cc.SetReadLimit(1 << 22)
	sc.SetReadLimit(1 << 22)
	t.Cleanup(func() { cc.CloseNow(); sc.CloseNow() })
	return NewCodec(cc), NewCodec(sc)
}

func TestCodecRoundTrip(t *testing.T) {
	cl, sv := pair(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	want := Frame{T: "req", ID: 7, Method: "POST", Path: "/v1/chat/completions",
		Header: map[string]string{"Content-Type": "application/json"}, Body: []byte{1, 2, 3}}
	if err := cl.Send(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := sv.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestCodecConcurrentSend(t *testing.T) {
	cl, sv := pair(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const n = 100
	var wg sync.WaitGroup
	for i := 1; i <= n; i++ {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			body := []byte(strings.Repeat("x", 2000))
			if err := cl.Send(ctx, Frame{T: "body", ID: id, Body: body}); err != nil {
				t.Error(err)
			}
		}(uint64(i))
	}
	seen := map[uint64]bool{}
	for i := 0; i < n; i++ {
		f, err := sv.Recv(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if f.T != "body" || len(f.Body) != 2000 || seen[f.ID] {
			t.Fatalf("bad or duplicate frame %d", f.ID)
		}
		seen[f.ID] = true
	}
	wg.Wait()
	if len(seen) != n {
		t.Fatalf("got %d frames", len(seen))
	}
}
