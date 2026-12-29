// Package passkey checks the passkeys that open the steward's desk (ADR 0090), through the WebAuthn
// library go-webauthn/webauthn. It holds the ceremonies that are under way and keeps nothing else: the
// caller stores each passkey's record.
//
// The desk has one user, so a passkey has no name to type. The relying party is the desk's own host, and a
// passkey answers no other. Each use asks for a face, a finger or the phone's code.
package passkey

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	// Life is how long a ceremony may take, from the challenge to the answer.
	Life = 5 * time.Minute

	maxOpen        = 1000 // ceremonies in all; the oldest leaves when another begins
	maxOpenAddress = 10
	maxAnswer      = 64 << 10
)

var (
	// ErrCeremony is an answer to a challenge that is over, was used or belongs to somebody else.
	ErrCeremony = errors.New("this sign-in is over: begin again")
	// ErrRefused is an answer that did not pass the check.
	ErrRefused = errors.New("this passkey does not open the desk")
)

// steward is the desk's one user. Its handle stands in each passkey, and says nothing of anybody.
type steward struct{ keys []webauthn.Credential }

var handle = []byte("communitytokens-steward-desk")

func (steward) WebAuthnID() []byte                           { return handle }
func (steward) WebAuthnName() string                         { return "The steward" }
func (steward) WebAuthnDisplayName() string                  { return "The steward of the Showcase" }
func (s steward) WebAuthnCredentials() []webauthn.Credential { return s.keys }

// ceremony is a challenge that waits for its answer.
type ceremony struct {
	data    webauthn.SessionData
	note    string // the caller's: the code that the registration began with
	address string
	begun   time.Time
}

// Door begins and finishes ceremonies.
type Door struct {
	lib *webauthn.WebAuthn
	now func() time.Time

	mu    sync.Mutex
	open  map[string]ceremony
	order []string // the ids, the oldest first; those that are over leave with the next sweep
}

// New is a door for the desk at origin, such as https://steward.communitytokens.org, whose host is host.
func New(host, origin string, now func() time.Time) (*Door, error) {
	lib, err := webauthn.New(&webauthn.Config{
		RPID: host, RPDisplayName: "The steward's desk", RPOrigins: []string{origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification: protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{Login: webauthn.TimeoutConfig{Timeout: Life}, Registration: webauthn.TimeoutConfig{Timeout: Life}},
	})
	if err != nil {
		return nil, err
	}
	return &Door{lib: lib, now: now, open: map[string]ceremony{}}, nil
}

// BeginRegister begins a registration and returns the options for the browser, and the id that its answer
// comes with. note comes back from FinishRegister. records are the passkeys that there are, which a phone
// does not register again.
func (d *Door) BeginRegister(address, note string, records []string) (options any, id string, err error) {
	s, err := userOf(records)
	if err != nil {
		return nil, "", err
	}
	creation, data, err := d.lib.BeginRegistration(s, webauthn.WithExclusions(webauthn.Credentials(s.keys).CredentialDescriptors()))
	if err != nil {
		return nil, "", err
	}
	return creation.Response, d.keep(ceremony{data: *data, note: note, address: address}), nil
}

// FinishRegister checks the browser's answer and returns the passkey's id and its record.
func (d *Door) FinishRegister(id string, answer []byte, records []string) (credential []byte, record, note string, err error) {
	c, ok := d.take(id)
	if !ok {
		return nil, "", "", ErrCeremony
	}
	s, err := userOf(records)
	if err != nil {
		return nil, "", "", err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(answer)
	if err != nil || len(answer) > maxAnswer {
		return nil, "", "", errors.Join(ErrRefused, err)
	}
	key, err := d.lib.CreateCredential(s, c.data, parsed)
	if err != nil {
		return nil, "", "", errors.Join(ErrRefused, err)
	}
	raw, err := json.Marshal(key)
	return key.ID, string(raw), c.note, err
}

// BeginOpen begins a sign-in with whichever passkey the browser finds.
func (d *Door) BeginOpen(address string) (options any, id string, err error) {
	assertion, data, err := d.lib.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, "", err
	}
	return assertion.Response, d.keep(ceremony{data: *data, address: address}), nil
}

// FinishOpen checks the browser's answer against the records, and returns the place in records of the
// passkey that opened, with its record as it stands now.
func (d *Door) FinishOpen(id string, answer []byte, records []string) (at int, record string, err error) {
	c, ok := d.take(id)
	if !ok {
		return 0, "", ErrCeremony
	}
	s, err := userOf(records)
	if err != nil {
		return 0, "", err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(answer)
	if err != nil || len(answer) > maxAnswer {
		return 0, "", errors.Join(ErrRefused, err)
	}
	find := func(_, user []byte) (webauthn.User, error) {
		if !bytes.Equal(user, handle) {
			return nil, ErrRefused
		}
		return s, nil
	}
	_, key, err := d.lib.ValidatePasskeyLogin(find, c.data, parsed)
	if err != nil {
		return 0, "", errors.Join(ErrRefused, err)
	}
	if key.Authenticator.CloneWarning { // a copy of the key counted on beside this one
		return 0, "", errors.Join(ErrRefused, errors.New("its counter went back"))
	}
	for i, k := range s.keys {
		if bytes.Equal(k.ID, key.ID) {
			raw, err := json.Marshal(key)
			return i, string(raw), err
		}
	}
	return 0, "", ErrRefused
}

func userOf(records []string) (steward, error) {
	s := steward{keys: make([]webauthn.Credential, len(records))}
	for i, r := range records {
		if err := json.Unmarshal([]byte(r), &s.keys[i]); err != nil {
			return s, err
		}
	}
	return s, nil
}

// keep holds a ceremony until its answer comes and returns its id. The oldest of an address with too many
// leaves, and so does the oldest of all.
func (d *Door) keep(c ceremony) string {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	id := base64.RawURLEncoding.EncodeToString(raw)
	c.begun = d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	same, first := 0, ""
	left := d.order[:0]
	for _, o := range d.order {
		was, ok := d.open[o]
		if !ok || c.begun.Sub(was.begun) >= Life {
			delete(d.open, o)
			continue
		}
		if was.address == c.address {
			if same++; same == 1 {
				first = o
			}
		}
		left = append(left, o)
	}
	d.order = left
	if same >= maxOpenAddress {
		delete(d.open, first)
	}
	if len(d.open) >= maxOpen {
		delete(d.open, d.order[0])
	}
	d.open[id] = c
	d.order = append(d.order, id)
	return id
}

// take ends the ceremony with this id, so that a challenge works once.
func (d *Door) take(id string) (ceremony, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c, ok := d.open[id]
	delete(d.open, id)
	return c, ok && d.now().Sub(c.begun) < Life
}
