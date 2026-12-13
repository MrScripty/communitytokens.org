// Package engine detects a local Ollama, LM Studio, vLLM or llama.cpp llama-server and lists its
// models.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

const (
	OllamaURL    = "http://127.0.0.1:11434"
	LMStudioURL  = "http://127.0.0.1:1234"
	VLLMURL      = "http://127.0.0.1:8000"
	LlamaURL     = "http://127.0.0.1:8080"
	probeTimeout = 2 * time.Second
)

// The names an OpenAI-shaped server can take.
const (
	NameLMStudio = "LM Studio"
	NameVLLM     = "vLLM"
	NameLlama    = "llama.cpp llama-server"
	NameGeneric  = "OpenAI-compatible server"
)

// Detect probes Ollama (11434), LM Studio (1234), vLLM (8000) and llama-server (8080), in that
// order, on their default loopback ports and takes the first that answers.
func Detect(ctx context.Context) (proto.EngineInfo, []proto.Model, error) {
	return detect(ctx, OllamaURL, LMStudioURL, VLLMURL, LlamaURL)
}

// DetectAt probes base, the engine address a producer's agent was enrolled with, as Ollama and
// then as an OpenAI-shaped server. A server that none of the replies names is LM Studio on its
// own port (1234) and an OpenAI-compatible server anywhere else.
func DetectAt(ctx context.Context, base string) (proto.EngineInfo, []proto.Model, error) {
	info, models, oerr := detectOllama(ctx, base)
	if oerr == nil {
		return info, models, nil
	}
	fallback := NameGeneric
	if strings.HasSuffix(strings.TrimSuffix(base, "/"), ":1234") {
		fallback = NameLMStudio
	}
	info, models, oaerr := detectOpenAI(ctx, base, fallback)
	if oaerr == nil {
		return info, models, nil
	}
	return proto.EngineInfo{}, nil, fmt.Errorf("no engine answers at %s: as Ollama (%w); as an OpenAI-compatible server (%w)", base, oerr, oaerr)
}

// NoEngineError says in plain words that no model server answered. The four probe errors stay in
// Causes and on the Unwrap chain for a caller that wants the detail; Error never prints them.
type NoEngineError struct {
	Looked string
	Causes []error
}

func (e *NoEngineError) Error() string {
	return "no AI model is running on this computer.\n" +
		"Start Ollama, LM Studio, vLLM or llama.cpp's llama-server with a model, then run this command again, " +
		"or press Get the command for a new one after 10 minutes.\n" +
		"(Looked for " + e.Looked + ".)"
}

func (e *NoEngineError) Unwrap() []error { return e.Causes }

func detect(ctx context.Context, ollamaURL, lmURL, vllmURL, llamaURL string) (proto.EngineInfo, []proto.Model, error) {
	info, models, oerr := detectOllama(ctx, ollamaURL)
	if oerr == nil {
		return info, models, nil
	}
	info, models, lerr := detectOpenAI(ctx, lmURL, NameLMStudio)
	if lerr == nil {
		return info, models, nil
	}
	info, models, verr := detectOpenAI(ctx, vllmURL, NameGeneric)
	if verr == nil {
		return info, models, nil
	}
	info, models, perr := detectOpenAI(ctx, llamaURL, NameGeneric)
	if perr == nil {
		return info, models, nil
	}
	port := func(u string) string { return u[strings.LastIndex(u, ":")+1:] }
	return proto.EngineInfo{}, nil, &NoEngineError{
		Looked: fmt.Sprintf("Ollama on port %s, LM Studio on %s, vLLM on %s, llama-server on %s",
			port(ollamaURL), port(lmURL), port(vllmURL), port(llamaURL)),
		Causes: []error{
			fmt.Errorf("looking for Ollama at %s: %w", strings.TrimPrefix(ollamaURL, "http://"), oerr),
			fmt.Errorf("looking for LM Studio at %s: %w", strings.TrimPrefix(lmURL, "http://"), lerr),
			fmt.Errorf("looking for vLLM at %s: %w", strings.TrimPrefix(vllmURL, "http://"), verr),
			fmt.Errorf("looking for llama-server at %s: %w", strings.TrimPrefix(llamaURL, "http://"), perr),
		},
	}
}

// get fetches path under base and decodes JSON into out, within the probe timeout.
func get(ctx context.Context, base, path string, out any) error {
	return do(ctx, http.MethodGet, base+path, nil, out)
}

func do(ctx context.Context, method, url string, body io.Reader, out any) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// detectOllama reads the version, the model list and each model's /api/show. A field neither
// /api/tags nor /api/show gives stays empty: the card shows only what the engine says.
func detectOllama(ctx context.Context, base string) (proto.EngineInfo, []proto.Model, error) {
	var ver struct {
		Version string `json:"version"`
	}
	if err := get(ctx, base, "/api/version", &ver); err != nil {
		return proto.EngineInfo{}, nil, err
	}
	if ver.Version == "" { // some other server on Ollama's port
		return proto.EngineInfo{}, nil, errors.New("no version in the /api/version reply")
	}
	var tags struct {
		Models []struct {
			Name    string `json:"name"`
			Details struct {
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
				ContextLength     int    `json:"context_length"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := get(ctx, base, "/api/tags", &tags); err != nil {
		return proto.EngineInfo{}, nil, err
	}
	loaded := loadedContexts(ctx, base)
	models := make([]proto.Model, 0, len(tags.Models))
	for _, t := range tags.Models {
		m := proto.Model{
			Name:          t.Name,
			Parameters:    t.Details.ParameterSize,
			Quantization:  t.Details.QuantizationLevel,
			ContextLength: t.Details.ContextLength,
		}
		served := 0
		if show, ok := showModel(ctx, base, t.Name); ok {
			// /api/tags leaves these empty for some builds (Qwen4's MLX nvfp4 on 0.40.21); /api/show has them.
			if n := contextLength(show.ModelInfo); n > 0 {
				m.ContextLength = n
			}
			if m.Parameters == "" {
				m.Parameters = show.Details.ParameterSize
			}
			if m.Parameters == "" {
				m.Parameters = parameterCount(show.ModelInfo)
			}
			if m.Quantization == "" {
				m.Quantization = show.Details.QuantizationLevel
			}
			served = NumCtx(show.Parameters)
		}
		if served == 0 {
			served = loaded[t.Name]
		}
		switch {
		case served > 0:
			m.ContextLength, m.ContextLabel = served, ContextServed
		case m.ContextLength > 0:
			m.ContextLabel = ContextMaximum
		}
		models = append(models, m)
	}
	return proto.EngineInfo{Name: "Ollama", Version: ver.Version, BaseURL: base}, models, nil
}

// The labels of a model's ContextLength.
const (
	ContextServed  = "served"        // the context Ollama serves the model with
	ContextMaximum = "model maximum" // the longest context the model takes; Ollama may serve less
)

// loadedContexts reads /api/ps: the context each loaded model was loaded with, by name and by
// model. Empty when Ollama does not say (an older Ollama, or nothing loaded).
func loadedContexts(ctx context.Context, base string) map[string]int {
	var ps struct {
		Models []struct {
			Name          string          `json:"name"`
			Model         string          `json:"model"`
			ContextLength json.RawMessage `json:"context_length"`
		} `json:"models"`
	}
	out := map[string]int{}
	if get(ctx, base, "/api/ps", &ps) != nil {
		return out
	}
	for _, m := range ps.Models {
		if n := wholeNumber(m.ContextLength); n > 0 {
			for _, name := range []string{m.Model, m.Name} {
				if name != "" {
					out[name] = n
				}
			}
		}
	}
	return out
}

// NumCtx reads num_ctx from /api/show's parameters, which Ollama writes one per line as
// "name<spaces>value"; the last one wins, as Ollama applies them. 0 when it is not set.
func NumCtx(params string) int {
	n := 0
	for _, line := range strings.Split(params, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "num_ctx" {
			v, err := strconv.Atoi(f[1])
			if err != nil || v <= 0 {
				v = 0
			}
			n = v
		}
	}
	return n
}

type ollamaShow struct {
	Details struct {
		ParameterSize     string `json:"parameter_size"`
		QuantizationLevel string `json:"quantization_level"`
	} `json:"details"`
	ModelInfo  map[string]json.RawMessage `json:"model_info"`
	Parameters string                     `json:"parameters"`
}

// showModel asks /api/show about one model. ok is false when the call fails.
func showModel(ctx context.Context, base, name string) (ollamaShow, bool) {
	reqBody, _ := json.Marshal(map[string]string{"model": name})
	var show ollamaShow
	err := do(ctx, http.MethodPost, base+"/api/show", strings.NewReader(string(reqBody)), &show)
	return show, err == nil
}

// contextLength reads model_info's "<general.architecture>.context_length". Without an
// architecture it takes a context_length key only when there is exactly one; otherwise 0.
func contextLength(mi map[string]json.RawMessage) int {
	var arch string
	if json.Unmarshal(mi["general.architecture"], &arch) == nil && arch != "" {
		return wholeNumber(mi[arch+".context_length"])
	}
	n, found := 0, 0
	for k, v := range mi {
		if strings.HasSuffix(k, ".context_length") {
			n, found = wholeNumber(v), found+1
		}
	}
	if found != 1 {
		return 0
	}
	return n
}

// wholeNumber is raw as a positive int, or 0 when it is anything else.
func wholeNumber(raw json.RawMessage) int {
	var n int64
	if json.Unmarshal(raw, &n) != nil || n <= 0 || n > math.MaxInt32 {
		return 0
	}
	return int(n)
}

// parameterCount writes model_info's general.parameter_count as Ollama writes parameter_size:
// 56.8B, 494.03M, 135K. "" when there is no positive whole count.
func parameterCount(mi map[string]json.RawMessage) string {
	var n uint64
	if json.Unmarshal(mi["general.parameter_count"], &n) != nil || n == 0 {
		return ""
	}
	whole := func(f float64) bool { return f == math.Floor(f) }
	switch f := float64(n); {
	case n >= 1e9:
		if f /= 1e9; whole(f) {
			return fmt.Sprintf("%.0fB", f)
		}
		return fmt.Sprintf("%.1fB", f)
	case n >= 1e6:
		if f /= 1e6; whole(f) {
			return fmt.Sprintf("%.0fM", f)
		}
		return fmt.Sprintf("%.2fM", f)
	case n >= 1e3:
		return fmt.Sprintf("%.0fK", f/1e3)
	}
	return strconv.FormatUint(n, 10)
}

// detectOpenAI lists the models of an OpenAI-shaped server from /v1/models and names it from its
// own replies. fallback names a server none of them identifies.
//
// The reply shapes, from the engines' own documentation and source:
//
//	vLLM (vllm-project/vllm): GET /version is {"version": ...} (vllm/entrypoints/serve/
//	instrumentator/basic.py); each /v1/models entry is a ModelCard with "owned_by": "vllm" and
//	"max_model_len", the context the server runs the model with (vllm/entrypoints/openai/protocol.py).
//	llama-server (ggml-org/llama.cpp, tools/server/README.md): each /v1/models entry has
//	"owned_by": "llamacpp"; GET /props has default_generation_settings.n_ctx, the context the
//	server runs with, and model_path.
func detectOpenAI(ctx context.Context, base, fallback string) (proto.EngineInfo, []proto.Model, error) {
	var list struct {
		Data []struct {
			ID          string `json:"id"`
			OwnedBy     string `json:"owned_by"`
			MaxModelLen int    `json:"max_model_len"`
		} `json:"data"`
	}
	if err := get(ctx, base, "/v1/models", &list); err != nil {
		return proto.EngineInfo{}, nil, err
	}
	if list.Data == nil {
		return proto.EngineInfo{}, nil, errors.New("no model list in /v1/models reply")
	}
	info := proto.EngineInfo{Name: fallback, BaseURL: base}
	ownedBy := ""
	if len(list.Data) > 0 {
		ownedBy = list.Data[0].OwnedBy
	}
	servedCtx := 0
	switch ownedBy {
	case "vllm":
		info.Name = NameVLLM
		var ver struct {
			Version string `json:"version"`
		}
		if get(ctx, base, "/version", &ver) == nil {
			info.Version = ver.Version
		}
	case "llamacpp":
		info.Name = NameLlama
		var props struct {
			Settings struct {
				NCtx int `json:"n_ctx"`
			} `json:"default_generation_settings"`
		}
		if get(ctx, base, "/props", &props) == nil && props.Settings.NCtx > 0 {
			servedCtx = props.Settings.NCtx
		}
	}
	models := make([]proto.Model, 0, len(list.Data))
	for _, d := range list.Data {
		m := proto.Model{Name: d.ID}
		n := servedCtx
		if info.Name == NameVLLM {
			n = d.MaxModelLen
		}
		if n > 0 {
			m.ContextLength, m.ContextLabel = n, ContextServed
		}
		models = append(models, m)
	}
	return info, models, nil
}
