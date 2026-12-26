package eta

import (
	"testing"
	"time"
)

func TestAssignedUsesLaterOfFoodAndRider(t *testing.T) {
	if got := Assigned(10*time.Minute, 4*time.Minute, 8*time.Minute); got != 18*time.Minute {
		t.Fatal(got)
	}
}
