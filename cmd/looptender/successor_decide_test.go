package main

import (
	"errors"
	"testing"
)

// The pure decision, on every platform.
func TestDecideSuccessor(t *testing.T) {
	notOwner := errors.New("owned by another thread")
	cases := []struct {
		name string
		r    successorRequest
		want string
		err  error
	}{
		{"person declares", successorRequest{LoopThread: "thr_old", Thread: "thr_new"}, successorDeclared, nil},
		{"owner declares", successorRequest{Caller: "thr_owner", Owner: "thr_owner", LoopThread: "thr_old", Thread: "thr_new"}, successorDeclared, nil},
		{"loop's own thread declares with no recorded owner", successorRequest{Caller: "thr_old", LoopThread: "thr_old", Thread: "thr_new"}, successorDeclared, nil},
		{"another thread with no recorded owner is refused", successorRequest{Caller: "thr_other", LoopThread: "thr_old", Thread: "thr_new"}, "", errSuccessorNotOwner},
		{"a thread that does not own the loop is refused", successorRequest{Caller: "thr_other", Owner: "thr_owner", OwnerErr: notOwner, LoopThread: "thr_old", Thread: "thr_new"}, "", errSuccessorNotOwner},
		{"another loop's supervised session is not a person", successorRequest{Supervised: "other", LoopThread: "thr_old", Thread: "thr_new"}, "", errSuccessorNotOwner},
		{"the loop's own headless session declares", successorRequest{Supervised: "this", LoopThread: "thr_old", Thread: "thr_new"}, successorDeclared, nil},
		{"the successor named by the declaration cannot clear it", successorRequest{Caller: "thr_new", Owner: "thr_owner", OwnerErr: notOwner, LoopThread: "thr_old", Clear: true, Current: "thr_new"}, "", errSuccessorNotOwner},
		{"own thread is not a successor", successorRequest{LoopThread: "thr_old", Thread: "thr_old"}, "", errSuccessorSelf},
		{"not a thread ID", successorRequest{LoopThread: "thr_old", Thread: "Continue from @thread:thr_new"}, "", errSuccessorThread},
		{"person replaces", successorRequest{LoopThread: "thr_old", Thread: "thr_newer", Current: "thr_new"}, successorReplaced, nil},
		{"same again", successorRequest{LoopThread: "thr_old", Thread: "thr_new", Current: "thr_new"}, successorUnchanged, nil},
		{"person clears", successorRequest{LoopThread: "thr_old", Clear: true, Current: "thr_new"}, successorCleared, nil},
		{"nothing to clear", successorRequest{LoopThread: "thr_old", Clear: true}, successorNone, nil},
	}
	for _, c := range cases {
		got, err := decideSuccessor(c.r)
		if got != c.want || (c.err == nil) != (err == nil) || (c.err != nil && !errors.Is(err, c.err)) {
			t.Errorf("%s: got %q, %v; want %q, %v", c.name, got, err, c.want, c.err)
		}
	}
}
