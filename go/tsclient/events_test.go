package tsclient

import (
	"testing"

	"tailscale.com/ipn"
)

func TestStateEventFilter(t *testing.T) {
	state := ipn.Running
	prefs := ipn.NewPrefs().View()
	message := "state error"
	for _, tc := range []struct {
		n ipn.Notify
		want bool
	}{
		{ipn.Notify{}, false},
		{ipn.Notify{State: &state}, true},
		{ipn.Notify{Prefs: &prefs}, true},
		{ipn.Notify{ErrMessage: &message}, true},
	} {
		if got := isStateEvent(tc.n); got != tc.want {
			t.Fatalf("state event = %v, want %v", got, tc.want)
		}
	}
}
