package scenario

import (
	"os"
	"testing"
	"time"
)

func hangControl(t *testing.T) {
	if os.Getenv("HANG_PART") != "1" {
		return
	}
	t.Run("stuck", func(t *testing.T) {
		t.Parallel()
		time.Sleep(time.Hour)
	})
}

func TestHangControl00(t *testing.T) { hangControl(t) }

func TestHangControl01(t *testing.T) { hangControl(t) }

func TestHangControl02(t *testing.T) { hangControl(t) }

func TestHangControl03(t *testing.T) { hangControl(t) }

func TestHangControl04(t *testing.T) { hangControl(t) }

func TestHangControl05(t *testing.T) { hangControl(t) }

func TestHangControl06(t *testing.T) { hangControl(t) }

func TestHangControl07(t *testing.T) { hangControl(t) }

func TestHangControl08(t *testing.T) { hangControl(t) }

func TestHangControl09(t *testing.T) { hangControl(t) }

func TestHangControl10(t *testing.T) { hangControl(t) }

func TestHangControl11(t *testing.T) { hangControl(t) }
