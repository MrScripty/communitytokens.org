package web

import _ "embed"

//go:embed browser-node.html
var browserNodeSource string

// BrowserNode.exe: a room under the roof with one computer in it, and the house from outside, where each shared
// tab is a window with its light on.
var _ = stand(browserNodeSource, Frame{
	Path:    "/browser-node",
	Title:   "BrowserNode.exe · Community Tokens",
	Line:    "Run a small local WebAssembly or on-device AI model in your browser tab, and optionally lend it as a vouched community compute worker.",
	Name:    "BrowserNode",
	Sheets:  []string{"/browser-node.css"},
	Modules: []string{"/browser-node.js"},
	Parts: []Part{
		{To: "bn-load-step", Name: "Load a model", Brief: "Load", Icon: "/img/icons/gpu-chip-24.png"},
		{To: "bn-test-step", Name: "Test", Brief: "Test", Icon: "/img/icons/transcript-24.png"},
		{To: "bn-share-step", Name: "Share", Brief: "Share", Icon: "/img/icons/linked-computers-24.png"},
		{To: "bn-live-window", Name: "Online tabs", Brief: "Online", Icon: "/img/icons/globe-24.png"},
	},
	Walkers: []string{"bear", "robot-teal", "frog"},
})
