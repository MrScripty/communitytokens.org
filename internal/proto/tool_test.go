package proto

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// testKey is a fixed key so every receipt byte in these tests is repeatable.
func testKey() (ed25519.PrivateKey, ed25519.PublicKey) { return keyFromSeed(7) }

func keyFromSeed(b byte) (ed25519.PrivateKey, ed25519.PublicKey) {
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, ed25519.SeedSize))
	return priv, ed25519.PublicKey(priv[32:])
}

func testReceipt() Receipt {
	return Receipt{V: 1, Gateway: "communitytokens.org", KeyID: "0123456789abcdef", Call: "c-42",
		Node: "sevs-node", Tool: "echo", PluginSHA256: "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		ManifestSHA256: "2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae", TS: 1765800000,
		ArgsSHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}
}

func TestReceiptRoundTrip(t *testing.T) {
	priv, pub := testKey()
	want := testReceipt()
	body, sig, err := SignReceipt(priv, want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := VerifyReceipt(pub, body, sig)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestReceiptTamper(t *testing.T) {
	priv, pub := testKey()
	body, sig, err := SignReceipt(priv, testReceipt())
	if err != nil {
		t.Fatal(err)
	}
	badBody := bytes.Clone(body)
	badBody[len(badBody)/2] ^= 1
	badSig := bytes.Clone(sig)
	badSig[0] ^= 1
	_, otherPub := keyFromSeed(9)
	for name, c := range map[string]struct {
		pub       ed25519.PublicKey
		body, sig []byte
	}{
		"body":      {pub, badBody, sig},
		"signature": {pub, body, badSig},
		"key":       {otherPub, body, sig},
		"short sig": {pub, body, sig[:10]},
		"short key": {pub[:5], body, sig},
	} {
		if _, err := VerifyReceipt(c.pub, c.body, c.sig); err == nil {
			t.Errorf("%s: verified", name)
		}
	}
}

func TestReceiptStrictDecode(t *testing.T) {
	priv, pub := testKey()
	for name, body := range map[string]string{
		"unknown field": `{"v":1,"gateway":"g","kid":"k","call":"c","node":"n","tool":"t","ts":1,"args_sha256":"a","extra":1}`,
		"key label":     `{"v":1,"gateway":"g","kid":"k","call":"c","node":"n","tool":"t","key":"l","ts":1,"args_sha256":"a"}`,
		"trailing data": `{"v":1,"gateway":"g","kid":"k","call":"c","node":"n","tool":"t","ts":1,"args_sha256":"a"} {}`,
		"not an object": `[]`,
	} {
		// A valid signature over the bytes: the strict decode alone refuses them.
		sig := ed25519.Sign(priv, []byte(body))
		if _, err := VerifyReceipt(pub, []byte(body), sig); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestReceiptBytes(t *testing.T) {
	priv, _ := testKey()
	body, _, err := SignReceipt(priv, testReceipt())
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"v":1,"gateway":"communitytokens.org","kid":"0123456789abcdef","call":"c-42","node":"sevs-node","tool":"echo","plugin_sha256":"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08","manifest_sha256":"2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae","ts":1765800000,"args_sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}`
	if string(body) != want {
		t.Fatalf("receipt bytes changed:\n got %s\nwant %s", body, want)
	}
}

func TestGatewayKeyID(t *testing.T) {
	_, pub := testKey()
	sum := sha256.Sum256(pub)
	if got, want := GatewayKeyID(pub), hex.EncodeToString(sum[:])[:16]; got != want || len(got) != 16 {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestToolFrameJSON(t *testing.T) {
	// json.Marshal compacts a RawMessage, so the compact form is what survives.
	args := json.RawMessage(`{"b":1,"a":["x"]}`)
	want := ToolFrame{T: "call", ID: 3, Tool: "echo", SHA256: strings.Repeat("ab", 32), ManifestSHA256: strings.Repeat("cd", 32), Args: args, Receipt: []byte{1, 2}, Sig: []byte{3}}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeToolFrame(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Args, args) {
		t.Fatalf("args changed: %s", got.Args)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if !bytes.Contains(b, []byte(`"sha256":"`+want.SHA256+`"`)) || !bytes.Contains(b, []byte(`"manifest_sha256":"`+want.ManifestSHA256+`"`)) {
		t.Fatalf("call frame %s holds no sha256 or manifest_sha256", b)
	}
	pb, _ := json.Marshal(ToolFrame{T: "ping"})
	if string(pb) != `{"t":"ping"}` {
		t.Fatalf("empty fields not omitted: %s", pb)
	}
	hb, _ := json.Marshal(ToolFrame{T: "hello", Node: &NodeCard{Version: "1", OS: "linux", Arch: "amd64", MaxCalls: 4,
		Plugins: []NodePlugin{{Name: "p", SHA256: "ab", ManifestSHA256: "cd"}}}})
	if string(hb) != `{"t":"hello","node":{"version":"1","os":"linux","arch":"amd64","max_calls":4,"plugins":[{"name":"p","sha256":"ab","manifest_sha256":"cd"}]}}` {
		t.Fatalf("hello: %s", hb)
	}
	rb, _ := json.Marshal(ToolFrame{T: "result", ID: 1, Text: "hi", IsError: true, Err: ToolErrBusy})
	if string(rb) != `{"t":"result","id":1,"text":"hi","is_error":true,"e":"busy"}` {
		t.Fatalf("result: %s", rb)
	}
	if _, err := DecodeToolFrame([]byte(`{`)); err == nil {
		t.Fatal("malformed frame decoded")
	}
}

func toolPair(t *testing.T) (client, server *ToolCodec) {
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
	//nolint:bodyclose // coder/websocket: "You never need to close resp.Body yourself."
	cc, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sc := <-srvCh
	t.Cleanup(func() { _ = cc.CloseNow(); _ = sc.CloseNow() })
	return NewToolCodec(cc), NewToolCodec(sc)
}

func TestToolCodec(t *testing.T) {
	cl, sv := toolPair(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	want := ToolFrame{T: "call", ID: 9, Tool: "echo", Args: json.RawMessage(`{"q":"hi"}`), Receipt: []byte("r"), Sig: []byte("s")}
	if err := sv.Send(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := cl.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	reply := ToolFrame{T: "result", ID: 9, Text: "hi"}
	if err := cl.Send(ctx, reply); err != nil {
		t.Fatal(err)
	}
	if got, err = sv.Recv(ctx); err != nil || !reflect.DeepEqual(got, reply) {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestValidNodeToken(t *testing.T) {
	good := NodeTokenPrefix + strings.Repeat("a", 26) + strings.Repeat("7", 26)
	if !ValidNodeToken(good) {
		t.Fatal("ValidNodeToken refuses cte_ and 52 lower-case base32 characters")
	}
	for _, bad := range []string{"", NodeTokenPrefix, good[:len(good)-1], good + "a", "CTE_" + good[4:], NodeTokenPrefix + strings.Repeat("A", 52),
		NodeTokenPrefix + strings.Repeat("1", 52), NodeTokenPrefix + strings.Repeat("8", 52), "ctk_" + good[4:], NodeTokenPrefix + strings.Repeat("é", 26)} {
		if ValidNodeToken(bad) {
			t.Errorf("ValidNodeToken(%.12q) = true, want false", bad)
		}
	}
}
