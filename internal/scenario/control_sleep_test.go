package scenario

import (
	"testing"
	"time"
)

func TestScenarioControlSleepsPastTheLimit(t *testing.T) {
	time.Sleep(11 * time.Minute)
}
