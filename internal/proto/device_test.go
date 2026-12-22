package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestModelDeviceWireKey pins the optional device a model carries on the card (ADR 0043). It is
// left out when the engine does not say, so a card from such an engine encodes as before, and a
// gateway older than the key decodes the card without it.
func TestModelDeviceWireKey(t *testing.T) {
	b, err := json.Marshal(Model{Name: "qwen3-8b", ContextLength: 32768, Device: DeviceCPU})
	if err != nil {
		t.Fatal(err)
	}
	const golden = `{"Name":"qwen3-8b","Parameters":"","Quantization":"","ContextLength":32768,"device":"cpu"}`
	if string(b) != golden {
		t.Fatalf("wire format changed:\n got %s\nwant %s", b, golden)
	}
	var back Model
	if err := json.Unmarshal(b, &back); err != nil || back.Device != DeviceCPU {
		t.Fatalf("decode: %+v %v", back, err)
	}
	if b, _ = json.Marshal(Model{Name: "m"}); strings.Contains(string(b), "device") {
		t.Fatalf("a model without a device carries the key: %s", b)
	}
	var old struct{ Name string }
	if err := json.Unmarshal([]byte(golden), &old); err != nil || old.Name != "qwen3-8b" {
		t.Fatalf("older decode: %+v %v", old, err)
	}
}

// TestNormalizeDevice: a device is "cpu" or one of the GPU kinds, in lower case. Anything else,
// including a name past the list, is no device, so no text an engine chose reaches a page.
func TestNormalizeDevice(t *testing.T) {
	for in, want := range map[string]string{
		"cpu": "cpu", " CUDA ": "cuda", "ROCm": "rocm", "vulkan": "vulkan", "Metal": "metal", "sycl": "sycl", "OpenCL": "opencl",
		"": "", "gpu": "", "npu": "", "cuda:0": "", "<b>cpu</b>": "", strings.Repeat("cuda", 100): "",
	} {
		if got := NormalizeDevice(in); got != want {
			t.Errorf("NormalizeDevice(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCardServesOnGPU: a card's GPU does a shared model's work unless every shared model says it
// runs on the CPU. A model that names no device may run on the GPU, so the card's GPU counts, as
// it did before models named one. A card without a GPU never does.
func TestCardServesOnGPU(t *testing.T) {
	gpu := Hardware{GPU: "NVIDIA GeForce RTX 5090 (32 GB)"}
	cores := Hardware{GPUCores: 40}
	for _, tc := range []struct {
		name string
		hw   Hardware
		devs []string
		want bool
	}{
		{"every model on the cpu", gpu, []string{"cpu", "CPU"}, false},
		{"apple cores, model on the cpu", cores, []string{"cpu"}, false},
		{"one model on the gpu", gpu, []string{"cpu", "cuda"}, true},
		{"one model says nothing", gpu, []string{"cpu", ""}, true},
		{"one model names an unknown device", gpu, []string{"cpu", "npu"}, true},
		{"no model says", gpu, []string{"", ""}, true},
		{"no models", gpu, nil, true},
		{"no gpu", Hardware{}, []string{"cuda"}, false},
	} {
		c := Card{Hardware: tc.hw}
		for _, d := range tc.devs {
			c.Models = append(c.Models, Model{Name: "m", Device: d})
		}
		if got := c.ServesOnGPU(); got != tc.want {
			t.Errorf("%s: ServesOnGPU() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
