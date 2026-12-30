package contextwindow

import (
	"os"
	"testing"
	"time"
)

func hangControl(t *testing.T) {
	if os.Getenv("HANG_PART") != "3" {
		return
	}
	time.Sleep(time.Hour)
}

func TestHangControl00(t *testing.T) { hangControl(t) }
