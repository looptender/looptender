package supervise

import (
	"os"

	"github.com/looptender/looptender/internal/hostcheck"
)

func init() {
	hostcheck.PinForTests(hostcheck.Fixed())
	os.Setenv(hostcheck.FixedEnv, "1")
}
