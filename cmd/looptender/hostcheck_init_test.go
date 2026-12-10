package main

import (
	"os"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/hostcheck"
)

func init() {
	hostcheck.PinForTests(hostcheck.Fixed())
	os.Setenv(hostcheck.FixedEnv, "1")
	admission.PinForTests(admission.Default())
}
