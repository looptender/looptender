# Question hold

`go test ./internal/adapter/runner -run 'Question'` also covers the question hold for the generic ACP and Grok Build profiles: the capability each exchange declares (`TestACPGateDeclaresFormQuestionsForEveryProfile`), the generic gate's cancel-only answer and its failing-closed cases, the hold saved before anything is written in both exchanges, and a generic runner turn against the stand-in agent that holds, refuses a send and is adopted (`TestGenericACPRunnerHoldsOnATypedQuestion`).
