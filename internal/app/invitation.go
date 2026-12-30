package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"offlinebridge/internal/identity"
)

// The exact same invitation is inspected and dispatched. Accept raw text
// or an object, but neither case-folded aliases nor unknown/duplicate fields.
// JSON object strings get their own complete strict parse.
func decodeInvitationStrict(input json.RawMessage) (identity.Invitation, error) {
	var inv identity.Invitation
	raw := bytes.TrimSpace(input)
	invalid := errors.New("paste a valid OfflineBridge invitation")
	if len(raw) == 0 || len(raw) > 16384 || !utf8.Valid(raw) {
		return inv, invalid
	}
	if raw[0] == '"' {
		var text string
		if e := json.Unmarshal(raw, &text); e != nil {
			return inv, invalid
		}
		raw = []byte(strings.TrimSpace(text))
	}
	if len(raw) == 0 || len(raw) > 4096 || !utf8.Valid(raw) || raw[0] != '{' {
		return inv, invalid
	}
	var fields map[string]json.RawMessage
	if e := decodeStrict(raw, &fields, false); e != nil || len(fields) != 5 {
		return inv, invalid
	}
	for _, name := range []string{"version", "device", "address", "token", "expiresAt"} {
		if v, ok := fields[name]; !ok || len(v) == 0 || bytes.Equal(v, []byte("null")) {
			return inv, invalid
		}
	}
	var device map[string]json.RawMessage
	if e := decodeStrict(fields["device"], &device, false); e != nil || len(device) != 2 {
		return inv, invalid
	}
	for _, name := range []string{"id", "name"} {
		if v, ok := device[name]; !ok || len(v) == 0 || bytes.Equal(v, []byte("null")) {
			return inv, invalid
		}
	}
	if e := decodeStrict(raw, &inv, true); e != nil {
		return inv, invalid
	}
	if strings.ContainsRune(inv.Device.Name, utf8.RuneError) {
		return inv, invalid
	}
	return inv, nil
}

func (a *App) validatePairInvitation(inv identity.Invitation) error {
	token, badToken := base64.RawURLEncoding.Strict().DecodeString(inv.Token)
	if inv.Version != 1 || !identity.ValidID(inv.Device.ID) || inv.Device.ID == a.id.Local().ID ||
		!safeName(inv.Device.Name) || !validAddress(inv.Address) || len(inv.Token) != 43 ||
		badToken != nil || len(token) != 32 || !time.Now().Before(inv.ExpiresAt) {
		return errors.New("invalid or expired invitation")
	}
	return nil
}
