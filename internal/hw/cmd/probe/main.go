// Command probe prints the hardware and engine card this machine would send.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/past5/communitytokens.org/internal/engine"
	"github.com/past5/communitytokens.org/internal/hw"
	"github.com/past5/communitytokens.org/internal/proto"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	host, _ := os.Hostname()
	card := proto.Card{Hostname: host}
	var err error
	if card.Hardware, err = hw.Detect(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "hardware:", err)
	}
	if card.Engine, card.Models, err = engine.Detect(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "engine:", err)
	}
	b, _ := json.MarshalIndent(card, "", "  ")
	fmt.Println(string(b))
}
