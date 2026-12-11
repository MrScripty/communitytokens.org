// Package engine detects a local Ollama or LM Studio server and lists its models.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

const (
	OllamaURL    = "http://127.0.0.1:11434"
	LMStudioURL  = "http://127.0.0.1:1234"
	probeTimeout = 2 * time.Second
)

// Detect probes Ollama, then LM Studio, on their default loopback ports.
func Detect(ctx context.Context) (proto.EngineInfo, []proto.Model, error) {
	return detect(ctx, OllamaURL, LMStudioURL)
}

// DetectAt probes base, the engine address a producer's agent was enrolled with, as Ollama and
// then as LM Studio.
func DetectAt(ctx context.Context, base string) (proto.EngineInfo, []proto.Model, error) {
	info, models, oerr := detectOllama(ctx, base)
	if oerr == nil {
		return info, models, nil
	}
	info, models, lerr := detectLMStudio(ctx, base)
	if lerr == nil {
		return info, models, nil
	}
	return proto.EngineInfo{}, nil, fmt.Errorf("no engine answers at %s: as Ollama (%v); as LM Studio (%v)", base, oerr, lerr)
}

func detect(ctx context.Context, ollamaURL, lmURL string) (proto.EngineInfo, []proto.Model, error) {
	info, models, oerr := detectOllama(ctx, ollamaURL)
	if oerr == nil {
		return info, models, nil
	}
	info, models, lerr := detectLMStudio(ctx, lmURL)
	if lerr == nil {
		return info, models, nil
	}
	return proto.EngineInfo{}, nil, fmt.Errorf("no local engine found: Ollama at %s (%v); LM Studio at %s (%v)",
		strings.TrimPrefix(ollamaURL, "http://"), oerr, strings.TrimPrefix(lmURL, "http://"), lerr)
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
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func detectOllama(ctx context.Context, base string) (proto.EngineInfo, []proto.Model, error) {
	var ver struct {
		Version string `json:"version"`
	}
	if err := get(ctx, base, "/api/version", &ver); err != nil {
		return proto.EngineInfo{}, nil, err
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
	models := make([]proto.Model, 0, len(tags.Models))
	for _, t := range tags.Models {
		m := proto.Model{
			Name:          t.Name,
			Parameters:    t.Details.ParameterSize,
			Quantization:  t.Details.QuantizationLevel,
			ContextLength: t.Details.ContextLength,
		}
		if n := showContext(ctx, base, t.Name); n > 0 {
			m.ContextLength = n
		}
		models = append(models, m)
	}
	return proto.EngineInfo{Name: "Ollama", Version: ver.Version, BaseURL: base}, models, nil
}

// showContext asks /api/show for the model's context length (the "<arch>.context_length" key).
// It returns 0 when the call fails or the key is absent.
func showContext(ctx context.Context, base, name string) int {
	reqBody, _ := json.Marshal(map[string]string{"model": name})
	var show struct {
		ModelInfo map[string]any `json:"model_info"`
	}
	if err := do(ctx, http.MethodPost, base+"/api/show", strings.NewReader(string(reqBody)), &show); err != nil {
		return 0
	}
	for k, v := range show.ModelInfo {
		if strings.HasSuffix(k, ".context_length") {
			if f, ok := v.(float64); ok {
				return int(f)
			}
		}
	}
	return 0
}

func detectLMStudio(ctx context.Context, base string) (proto.EngineInfo, []proto.Model, error) {
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := get(ctx, base, "/v1/models", &list); err != nil {
		return proto.EngineInfo{}, nil, err
	}
	if list.Data == nil {
		return proto.EngineInfo{}, nil, errors.New("no model list in /v1/models reply")
	}
	models := make([]proto.Model, 0, len(list.Data))
	for _, d := range list.Data {
		models = append(models, proto.Model{Name: d.ID})
	}
	return proto.EngineInfo{Name: "LM Studio", BaseURL: base}, models, nil
}
