package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestRemovePersonReassignAndUnassign(t *testing.T) {
	st := openTestStore(t)

	party, err := st.CreateParty(
		"raclette",
		"Raclette",
		"",
		"",
		[]string{"Alex", "Sam", "Kim"},
		[]string{"Essen", "Getränke"},
		true,
	)
	if err != nil {
		t.Fatalf("CreateParty: %v", err)
	}

	// Item 1: non-basic item brought solely by Sam -> will be unassigned ("nicht zugeteilt")
	kaeseID, err := st.CreateItem(party.ID, "Essen", "Käse", "würzig", 1, false, "Sam", 1)
	if err != nil {
		t.Fatalf("CreateItem kaese: %v", err)
	}
	// Item 2: basic item brought by Sam -> will be reassigned to Alex
	weinID, err := st.CreateItem(party.ID, "Getränke", "Wein", "", 1, true, "Sam", 1)
	if err != nil {
		t.Fatalf("CreateItem wein: %v", err)
	}
	// Item 3: basic item already claimed by Kim (1) and Sam (1) -> Sam's claim reassigned to Kim (should merge to qty 2)
	gemueseID, err := st.CreateItem(party.ID, "Essen", "Gemüse", "", 2, true, "Kim", 1)
	if err != nil {
		t.Fatalf("CreateItem gemuese: %v", err)
	}
	if err := st.AddOrIncrementClaim(party.ID, gemueseID, "Sam", 1, ""); err != nil {
		t.Fatalf("AddOrIncrementClaim: %v", err)
	}

	items, err := st.ListItemsForParty(party.ID)
	if err != nil {
		t.Fatalf("ListItemsForParty: %v", err)
	}
	claimIDFor := func(itemID int64, person string) int64 {
		for _, it := range items {
			if it.ID != itemID {
				continue
			}
			for _, c := range it.Claims {
				if c.Person == person {
					return c.ID
				}
			}
		}
		t.Fatalf("claim not found for item %d person %s", itemID, person)
		return 0
	}

	res, err := st.RemovePersonFromParty(party.ID, "Sam", "", []ClaimReassignment{
		{ClaimID: claimIDFor(kaeseID, "Sam"), Target: ""},     // nicht zugeteilt
		{ClaimID: claimIDFor(weinID, "Sam"), Target: "alex"},  // case-insensitive -> canonical "Alex"
		{ClaimID: claimIDFor(gemueseID, "Sam"), Target: "Kim"}, // merge into Kim's existing claim
	})
	if err != nil {
		t.Fatalf("RemovePersonFromParty: %v", err)
	}
	if res.Reassigned != 2 || res.Unassigned != 1 {
		t.Fatalf("expected reassigned=2 unassigned=1, got %+v", res)
	}

	updatedParty, err := st.GetPartyBySlug("raclette")
	if err != nil {
		t.Fatalf("GetPartyBySlug: %v", err)
	}
	if len(updatedParty.Guests) != 2 || updatedParty.Guests[0] != "Alex" || updatedParty.Guests[1] != "Kim" {
		t.Fatalf("unexpected guests after removal: %v", updatedParty.Guests)
	}

	after, err := st.ListItemsForParty(party.ID)
	if err != nil {
		t.Fatalf("ListItemsForParty after: %v", err)
	}
	byID := map[int64]Item{}
	for _, it := range after {
		byID[it.ID] = it
	}

	// Käse must now be an open basic with 0 claims so it shows in "Fehlt noch".
	kaese := byID[kaeseID]
	if !kaese.IsBasic || kaese.Needed != 1 || len(kaese.Claims) != 0 {
		t.Fatalf("expected Käse to become open basic (needed=1, claims=0), got %+v", kaese)
	}

	// Wein must belong to canonical "Alex".
	wein := byID[weinID]
	if len(wein.Claims) != 1 || wein.Claims[0].Person != "Alex" || wein.Claims[0].Qty != 1 {
		t.Fatalf("expected Wein assigned to Alex, got %+v", wein.Claims)
	}

	// Gemüse must merge into a single claim for Kim with qty=2.
	gemuese := byID[gemueseID]
	if len(gemuese.Claims) != 1 || gemuese.Claims[0].Person != "Kim" || gemuese.Claims[0].Qty != 2 {
		t.Fatalf("expected Gemüse merged into Kim qty=2, got %+v", gemuese.Claims)
	}
}

func TestRemovePersonRejectsSelfReassign(t *testing.T) {
	st := openTestStore(t)
	party, err := st.CreateParty("p1", "P1", "", "", []string{"Alex"}, []string{"Essen"}, true)
	if err != nil {
		t.Fatalf("CreateParty: %v", err)
	}
	if _, err := st.CreateItem(party.ID, "Essen", "Brot", "", 1, false, "Alex", 1); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	_, err = st.RemovePersonFromParty(party.ID, "Alex", "alex", nil)
	if err != ErrInvalidReassignTarget {
		t.Fatalf("expected ErrInvalidReassignTarget, got %v", err)
	}
}

func TestHandleAdminRemoveGuestRequiresAdmin(t *testing.T) {
	st := openTestStore(t)
	_, err := st.CreateParty("p1", "P1", "", "", []string{"Alex", "Sam"}, []string{"Essen"}, true)
	if err != nil {
		t.Fatalf("CreateParty: %v", err)
	}

	srv := &Server{
		cfg:      Config{AdminPassword: "secret"},
		store:    st,
		hub:      NewHub(20, nil),
		logger:   newLogger("text", "error"),
		sessions: NewSessionManager("test-secret"),
		proxies:  ParseTrustedProxies("127.0.0.1/32"),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/p/{slug}/guests/remove", srv.requireAdmin(srv.handleAdminRemoveGuest))

	body, _ := json.Marshal(map[string]any{"person": "Sam"})
	req := httptest.NewRequest("POST", "/api/admin/p/p1/guests/remove", bytes.NewReader(body))
	req.RemoteAddr = "203.0.113.10:12345"
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin session, got %d", rr.Code)
	}
}
