package gateway

import (
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// deviceCard is a box with an NVIDIA GPU whose models run where devs say, one model per entry
// ("" says nothing).
func deviceCard(host string, devs ...string) proto.Card {
	c := noGPU(host)
	c.Hardware.GPU = "NVIDIA GeForce RTX 5090 (32 GB)"
	c.Models = nil
	for i, d := range devs {
		c.Models = append(c.Models, proto.Model{Name: host + "-m" + string(rune('1'+i)), Device: d})
	}
	return c
}

type deviceBoxJSON struct {
	Hardware struct {
		GPU string `json:"gpu"`
	} `json:"hardware"`
	Models []struct {
		Name   string `json:"name"`
		Device string `json:"device"`
	} `json:"models"`
}

// TestBoxViewsModelDevices: a box's public card keeps the hardware its agent detected, GPU
// included, and each model says where it runs when its engine said: on a box with one model on
// the GPU and one on the CPU, each model names its own. A device outside the list shows as none,
// as does a model whose engine said nothing (ADR 0043).
func TestBoxViewsModelDevices(t *testing.T) {
	e := newGatewayEnv(t, clockAt(demoNow), quietHub)
	e.online("mixed", deviceCard("mixed-host", "cuda", "cpu", "", "<b>npu</b>"))
	var c deviceBoxJSON
	e.do("GET", "/api/boxes/mixed", nil).want(t, 200).decode(t, &c)
	if c.Hardware.GPU != "NVIDIA GeForce RTX 5090 (32 GB)" {
		t.Errorf("card GPU %q, want the detected GPU", c.Hardware.GPU)
	}
	want := []string{"cuda", "cpu", "", ""}
	if len(c.Models) != len(want) {
		t.Fatalf("models %+v", c.Models)
	}
	for i, m := range c.Models {
		if m.Device != want[i] {
			t.Errorf("%s: device %q, want %q", m.Name, m.Device, want[i])
		}
	}
}

// TestEnrollStatusModelDevices: the enrollment status shows the browser that started it each
// model's device beside the machine's hardware.
func TestEnrollStatusModelDevices(t *testing.T) {
	e := newGatewayEnv(t, clockAt(demoNow), quietHub)
	var st startJSON
	e.start(e.invite(), "sevslaptop", "").want(t, 200).decode(t, &st)
	card := deviceCard("sevs-host", "cpu", "cuda")
	e.redeem(st.Code, &card).want(t, 200)
	var s struct {
		Machine struct {
			Hardware struct {
				GPU string `json:"gpu"`
			} `json:"hardware"`
			Models []struct {
				Device string `json:"device"`
			} `json:"models"`
		} `json:"machine"`
	}
	e.status(st.Code, st.BrowserSecret).want(t, 200).decode(t, &s)
	if s.Machine.Hardware.GPU == "" || len(s.Machine.Models) != 2 || s.Machine.Models[0].Device != "cpu" || s.Machine.Models[1].Device != "cuda" {
		t.Fatalf("machine %+v", s.Machine)
	}
}

// TestGPUContributorModelDevices: a box whose card names a GPU earns GPU Contributor unless every
// model it shares runs on the CPU, by its engine's word. One model on the GPU, or one that does
// not say where it runs, earns it as before.
func TestGPUContributorModelDevices(t *testing.T) {
	e := newGatewayEnv(t, newFakeClock(), quietHub)
	e.enroll("all-cpu", deviceCard("cpu-host", "cpu", "cpu"), "")
	e.enroll("mixed", deviceCard("mixed-host", "cpu", "cuda"), "")
	e.enroll("unsaid", deviceCard("unsaid-host", "cpu", ""), "")
	wantHeld(t, e, "all-cpu")
	wantHeld(t, e, "mixed", "gpu-contributor")
	wantHeld(t, e, "unsaid", "gpu-contributor")
}

// TestStatsGPUsSharedModelDevices: the network's shared GPUs, VRAM and cores count a box's GPU only
// when it does a shared model's work; the totals count every enrolled box's hardware. An online
// box whose every model runs on the CPU adds its GPU to the totals and not to what is shared.
func TestStatsGPUsSharedModelDevices(t *testing.T) {
	e := newGatewayEnv(t, clockAt(demoNow), quietHub)
	e.online("all-cpu", deviceCard("cpu-host", "cpu"))
	e.online("mixed", deviceCard("mixed-host", "cpu", "cuda"))
	apple := cardWith("mac-host", 48, 40, "m")
	apple.Models[0].Device = "cpu"
	e.online("mac-cpu", apple)
	var s statsJSON
	e.do("GET", "/api/stats", nil).want(t, 200).decode(t, &s)
	if s.GPUsShared != 1 || s.GPUsTotal != 3 || s.GPUVRAMGBShared != 32 || s.GPUVRAMGBTotal != 64 {
		t.Errorf("gpus shared/total %d/%d, vram %d/%d GB; want 1/3 and 32/64", s.GPUsShared, s.GPUsTotal, s.GPUVRAMGBShared, s.GPUVRAMGBTotal)
	}
	if s.GPUCoresShared != 0 || s.GPUCoresTotal != 40 {
		t.Errorf("gpu cores shared/total %d/%d, want 0/40", s.GPUCoresShared, s.GPUCoresTotal)
	}
}
