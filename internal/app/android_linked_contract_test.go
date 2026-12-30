package app

import "testing"

func TestAndroidLinkedReviewSerializedAlreadyPreservedTarget(t *testing.T) {
	a, p, dir := fixtureGrant(t)
	api := browser(t, a)
	incoming := "remote bytes"
	alt := "story (other " + syncF("story", incoming).SHA256[:8] + ")"
	syncWrite(t, dir, "story", "my draft")
	syncWrite(t, dir, alt, incoming)
	offer := fixtureSyncOffer(t, a, p, map[string]string{"story": incoming, alt: incoming})
	var receipt localOffer
	api.action(map[string]any{"action": "transferDetails", "direction": "incoming", "id": offer.ID}, &receipt)
	if !receipt.SyncReview || receipt.ManifestTruncated || receipt.FileCount != 2 || receipt.ProfileID != p.ID {
		t.Fatalf("not a complete approved linked receipt: count=%d,review=%t", receipt.FileCount, receipt.SyncReview)
	}
	var view syncPreview
	api.action(map[string]any{"action": "reviewIncoming", "id": offer.ID}, &view)
	if len(view.Incoming) != 2 || view.OfferID != offer.ID || view.ProfileID != p.ID {
		t.Fatal("wire review identity mismatch")
	}
	for _, r := range view.Incoming {
		staged := receipt.Progress[r.Original]
		if !staged.Done || staged.PublishedPath != r.Source || r.Original != r.OriginalPath || r.Target != alt || r.Kind != "skip" || !fileEqual(r.Expected, &r.File) {
			t.Fatalf("unexpected row %+v", r)
		}
		if r.Original == "story" && (len(r.Choices) != 2 || r.Choices[0] != "keep-both" || r.Choices[1] != "use-peer") {
			t.Fatal("wrong preserved-alternate choices")
		}
	}
	var outcome map[string][]string
	api.action(map[string]any{"action": "commitIncoming", "profileId": p.ID, "planId": view.ID}, &outcome)
	if len(outcome["applied"]) != 0 || len(outcome["skipped"]) != 2 || syncRead(t, dir, "story") != "my draft" || syncRead(t, dir, alt) != incoming {
		t.Fatal("default did not simply preserve both local originals")
	}
}
