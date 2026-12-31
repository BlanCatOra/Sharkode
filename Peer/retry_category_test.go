package peer

import "testing"

func TestRediscoverySymmetry(t *testing.T) {
	for category, want := range map[string]bool{"hostMap": true, "phoneMap": true, "noMap": true, "family": true, "ice": true, "channel": false, "answer": false, "dual6": false, "bothMap": false, "": false} {
		if retryCategory(category) != want {
			t.Error(category)
		}
	}
}
