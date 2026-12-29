package agent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// computerID names this computer to one gateway, so that the network's totals count its hardware
// once however many boxes it runs (ADR 0076): HMAC-SHA256 keyed by the machine id, over a fixed text
// and the gateway's host and port. The gateway cannot find the machine id from it, and another
// gateway gets another value. server is the address the agent dials, never one a gateway sent: a
// gateway that named another would get the value that other one holds. "" when machine is.
func computerID(machine, server string) string {
	if machine == "" {
		return ""
	}
	_, host, _ := strings.Cut(server, "://")
	mac := hmac.New(sha256.New, []byte(machine))
	mac.Write([]byte("communitytokens computer id " + strings.TrimSuffix(strings.ToLower(host), ":443")))
	return hex.EncodeToString(mac.Sum(nil))
}
