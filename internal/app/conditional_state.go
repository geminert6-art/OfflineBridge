package app

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
)

const (
	stateCheckHeader       = "X-OfflineBridge-State-Check"
	stateKnownHeader       = "X-OfflineBridge-State-Known"
	stateTagHeader         = "X-OfflineBridge-State-Tag"
	receiptKnownHeader     = "X-OfflineBridge-Receipts-Known"
	receiptTagHeader       = "X-OfflineBridge-Receipts-Tag"
	receiptUnchangedHeader = "X-OfflineBridge-Receipts-Unchanged"
)

var compactReceiptKeys = [...]string{"offers", "transfers", "history"}

func exactStateTag(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func exactKnownTag(r *http.Request, header, tag string) bool {
	known := r.Header.Values(header)
	return len(known) == 1 && subtle.ConstantTimeCompare([]byte(known[0]), []byte(tag)) == 1
}

// marshalStateSnapshot encodes a single fresh state projection. Encode the
// three receipt arrays exactly once, install their immutable RawMessages back
// into the snapshot, and hash the exact ordered JSON tuple. Full and partial
// bodies therefore correspond to the same bytes, even when other fields
// (live contact times, availability, settings, policy) change between polls.
func marshalStateSnapshot(view map[string]any) (payload []byte, receiptTag string, err error) {
	receipts := make([]json.RawMessage, 0, len(compactReceiptKeys))
	for _, key := range compactReceiptKeys {
		b, e := json.Marshal(view[key])
		if e != nil {
			return nil, "", e
		}
		raw := json.RawMessage(b)
		receipts = append(receipts, raw)
		view[key] = raw
	}
	tuple, e := json.Marshal(receipts)
	if e != nil {
		return nil, "", e
	}
	payload, e = json.Marshal(view)
	if e != nil {
		return nil, "", e
	}
	return append(payload, '\n'), exactStateTag(tuple), nil
}

// Conditional transport is only available after normal loopback host, session
// and GET checks. Recompute the complete state each time; no cache, invalidation
// list, omitted mutable metadata, or changed authorization. Clients may elect
// to retain exactly acknowledged receipt arrays in memory across fresh reads.
func (a *App) writeConditionalCompactState(w http.ResponseWriter, r *http.Request) {
	view := a.stateView(true)
	payload, receiptTag, err := marshalStateSnapshot(view)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	tag := exactStateTag(payload)
	// A partial response is possible only if the client's supplied exact
	// receipt tuple is current, even if the complete snapshot is different.
	unchanged := exactKnownTag(r, stateKnownHeader, tag)
	partial := !unchanged && exactKnownTag(r, receiptKnownHeader, receiptTag)
	if partial {
		for _, key := range compactReceiptKeys {
			delete(view, key)
		}
		payload, err = json.Marshal(view)
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		payload = append(payload, '\n')
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(stateTagHeader, tag)
	w.Header().Set(receiptTagHeader, receiptTag)
	if unchanged {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if partial {
		w.Header().Set(receiptUnchangedHeader, "1")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}
