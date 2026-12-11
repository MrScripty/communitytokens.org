package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/past5/communitytokens.org/internal/store"
)

// AdminUsage lists the admin commands Sev runs on the server over SSH.
const AdminUsage = `usage: ct-gateway admin [--db PATH] COMMAND
  invite NOTE          make a producer invite and print it; NOTE says who it is for
  pause-keys on|off    pause or resume consumer key issuance
  key-rate N           allow N consumer keys an hour from one address (default 5)
  max-tokens N         cap each answer at N tokens, 1 to 8192 (default 1024)
  disable-key ID       disable a key, by id or by the label the ledger shows
  disable-box NAME     disable a box: its agent is turned away; its card and ledger rows are hidden
  release-name NAME    delete a box and its token so the name can be enrolled again; its ledger rows stay`

// Admin runs one admin command against the database the serving gateway uses. Every change is in
// the database, which the serving process reads per request (the answer cap at most once in 2
// seconds), so it applies without a restart. It prints an invite to out and nothing else secret.
func Admin(ctx context.Context, st *store.Store, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(AdminUsage)
	}
	cmd, rest := args[0], args[1:]
	arg := func() (string, error) {
		if len(rest) != 1 || strings.TrimSpace(rest[0]) == "" {
			return "", fmt.Errorf("%s needs one argument\n%s", cmd, AdminUsage)
		}
		return strings.TrimSpace(rest[0]), nil
	}
	switch cmd {
	case "invite":
		note := strings.TrimSpace(strings.Join(rest, " "))
		if note == "" {
			return fmt.Errorf("invite needs a NOTE saying who it is for\n%s", AdminUsage)
		}
		inv := newSecret(prefixInvite)
		if err := st.InsertInvite(ctx, hashSecret(inv), note); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, inv); err != nil {
			return fmt.Errorf("the invite was stored, but writing it failed (%w): it is shown nowhere else, so make another", err)
		}
	case "pause-keys":
		a, err := arg()
		if err != nil {
			return err
		}
		v := map[string]string{"on": "1", "off": "0"}[a]
		if v == "" {
			return fmt.Errorf("pause-keys takes on or off\n%s", AdminUsage)
		}
		if err := st.SetSetting(ctx, settingKeysPaused, v); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, map[string]string{"1": "key issuance paused", "0": "key issuance open"}[v]); err != nil {
			return fmt.Errorf("%s is done, but writing its result failed: %w", cmd, err)
		}
	case "key-rate":
		a, err := arg()
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(a)
		if err != nil || n < 1 {
			return fmt.Errorf("key-rate takes a whole number of keys, 1 or more (pause-keys on stops issuance)\n%s", AdminUsage)
		}
		if err := st.SetSetting(ctx, settingKeyRate, strconv.Itoa(n)); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "%d keys an hour from one address\n", n); err != nil {
			return fmt.Errorf("%s is done, but writing its result failed: %w", cmd, err)
		}
	case "max-tokens":
		a, err := arg()
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(a)
		if err != nil || n < 1 || n > maxTokensCeiling {
			return fmt.Errorf("max-tokens takes a whole number of tokens from 1 to %d\n%s", maxTokensCeiling, AdminUsage)
		}
		if err := st.SetSetting(ctx, settingMaxTokens, strconv.Itoa(n)); err != nil {
			return err
		}
		unit := "tokens"
		if n == 1 {
			unit = "token"
		}
		if _, err := fmt.Fprintf(out, "%d %s per answer\n", n, unit); err != nil {
			return fmt.Errorf("%s is done, but writing its result failed: %w", cmd, err)
		}
	case "disable-key":
		a, err := arg()
		if err != nil {
			return err
		}
		k, err := st.DisableKey(ctx, a)
		if errors.Is(err, store.ErrNoRows) {
			return fmt.Errorf("no key with id or label %s", a)
		}
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "key %s (label %s) disabled\n", k.ID, k.Label); err != nil {
			return fmt.Errorf("%s is done, but writing its result failed: %w", cmd, err)
		}
	case "disable-box":
		a, err := arg()
		if err != nil {
			return err
		}
		if err := st.DisableBox(ctx, a); errors.Is(err, store.ErrNoRows) {
			return fmt.Errorf("no box %s", a)
		} else if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "box %s disabled; its agent is dropped within 15 seconds\n", a); err != nil {
			return fmt.Errorf("%s is done, but writing its result failed: %w", cmd, err)
		}
	case "release-name":
		a, err := arg()
		if err != nil {
			return err
		}
		if err := st.ReleaseBox(ctx, a); errors.Is(err, store.ErrNoRows) {
			return fmt.Errorf("no box %s", a)
		} else if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "box %s released; its ledger rows stay and its agent is dropped within 15 seconds\n", a); err != nil {
			return fmt.Errorf("%s is done, but writing its result failed: %w", cmd, err)
		}
	default:
		return fmt.Errorf("unknown command %q\n%s", cmd, AdminUsage)
	}
	return nil
}
