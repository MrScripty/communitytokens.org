// Command testplugin is the guest the sandbox tests run. It does one thing per
// call, chosen by the "do" argument.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/plugkit"
)

type args struct {
	Do      string `json:"do"`
	Text    string `json:"text"`
	N       int    `json:"n"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Addr    string `json:"addr"`
	Request struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"request"`
}

var counter int

var sink [][]byte

func fetchOnce(a args) (string, error) {
	resp, err := plugkit.Fetch(plugkit.Request{
		Method: a.Request.Method,
		URL:    a.Request.URL,
		Header: a.Request.Headers,
		Body:   []byte(a.Request.Body),
	})
	var fe *plugkit.FetchError
	if errors.As(err, &fe) {
		return fe.Code, nil
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d %s", resp.Status, resp.Body), nil
}

func handle(raw json.RawMessage) (string, error) {
	var a args
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", err
	}
	switch a.Do {
	case "echo":
		return a.Text, nil
	case "fail":
		return "", errors.New(a.Text)
	case "exit3":
		os.Exit(3)
	case "panic":
		panic("testplugin panic")
	case "spin":
		for {
		}
	case "sleep":
		time.Sleep(time.Duration(a.N) * time.Millisecond)
		return "woke", nil
	case "fetch_sleep":
		if _, err := fetchOnce(a); err != nil {
			return "", err
		}
		time.Sleep(time.Duration(a.N) * time.Millisecond)
		return "woke", nil
	case "fetch_spin":
		if _, err := fetchOnce(a); err != nil {
			return "", err
		}
		for {
		}
	case "hog":
		for {
			sink = append(sink, make([]byte, 1<<20))
			for i := range sink[len(sink)-1] {
				sink[len(sink)-1][i] = 1
			}
		}
	case "big":
		return strings.Repeat("x", a.N), nil
	case "counter":
		counter++
		return fmt.Sprint(counter), nil
	case "readfile":
		b, err := os.ReadFile(a.Path)
		if err != nil {
			return "error: " + err.Error(), nil
		}
		return string(b), nil
	case "env":
		return os.Getenv(a.Name) + "|" + fmt.Sprint(len(os.Environ())) + "|" + fmt.Sprint(len(os.Args)), nil
	case "dial":
		c, err := net.Dial("tcp", a.Addr)
		if err != nil {
			return "error: " + err.Error(), nil
		}
		_ = c.Close()
		return "connected", nil
	case "time":
		return time.Now().UTC().Format(time.RFC3339Nano), nil
	case "fetch":
		return fetchOnce(a)
	case "fetch_n":
		var last string
		for i := 0; i < a.N; i++ {
			s, err := fetchOnce(a)
			if err != nil {
				return "", err
			}
			last = s
		}
		return last, nil
	}
	if text, ok, err := rawCase(a.Do); ok {
		return text, err
	}
	return "", fmt.Errorf("unknown do %q", a.Do)
}

func main() { plugkit.Run(handle) }
