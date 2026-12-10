package conformance

import (
	"fmt"
	"io"
	"os"
)

func standInExampleLimits() int {
	fmt.Println(`{"blocked":false}`)
	return 0
}

func standInExampleAgent(dir string, situation Situation, args []string, generation string) int {
	session := ""
	for i, a := range args {
		if a == "--session" && i+1 < len(args) {
			session = args[i+1]
		}
	}
	prompt, _ := io.ReadAll(os.Stdin)
	record(dir, Sent{Prompt: string(prompt), Argv: args, Session: session})
	result := func(status, extra string) string {
		return `{"type":"result","status":"` + status + `","session":"` + standInSession + `"` + extra + `}`
	}
	progress := `{"type":"progress","session":"` + standInSession + `"}`
	switch situation {
	case MissingTerminal:
		fmt.Println(progress)
	case Idle:
		fmt.Println(progress)
		fmt.Println(result("ok", ""))
	case Waiting:
		fmt.Println(result("needs_input", ""))
		return 2
	case FailedCoded:
		fmt.Println(result("failed", `,"error":{"code":"quota_exceeded"}`))
		return 1
	case FailedProse:
		fmt.Println(result("failed", `,"error":{"code":"E_UNLISTED","message":"You have hit your usage limit (429)"}`))
		return 1
	case FailedUnmapped:
		fmt.Println(result("failed", `,"error":{"code":"fictional_new_code"}`))
		return 1
	case FailedStderr:
		fmt.Fprintln(os.Stderr, "rate limit exceeded (429), try again later")
		return 1
	case ExitNonZero:
		fmt.Println(result("ok", ""))
		return 1
	case Garbage:
		fmt.Println("All done! The task is complete.")
	case Active, Hanging, Crashed:
		work(dir, generation)
	case Oversized:
		filler(oversize)
		fmt.Println(result("ok", ""))
	}
	return 0
}
