// SPDX-License-Identifier: GPL-2.0-or-later
package core

// SavedVPN identifies an existing NetworkManager connection. The synchronizer
// must not create connections or change their settings.
type SavedVPN struct {
	Path, UUID, ProfileID string
	LastUsed              uint64
}

func MatchesRunning(s Snapshot, id string) bool {
	return ValidID(id) && s.Current == id && s.State == "Running" && s.WantRunning
}

// AdoptionTarget returns a matching saved connection only when the exact
// profile is already running and no Tailscale VPN is active or activating in NM.
// Duplicates are resolved by last-used time and then UUID, not display name.
func AdoptionTarget(s Snapshot, saved []SavedVPN, busy bool) (SavedVPN, bool) {
	var chosen SavedVPN
	if busy || !MatchesRunning(s, s.Current) {
		return chosen, false
	}
	for _, v := range saved {
		if v.Path == "" || v.UUID == "" || v.ProfileID != s.Current {
			continue
		}
		if chosen.Path == "" || v.LastUsed > chosen.LastUsed || (v.LastUsed == chosen.LastUsed && v.UUID < chosen.UUID) {
			chosen = v
		}
	}
	return chosen, chosen.Path != ""
}
