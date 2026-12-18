package main

import (
	"testing"
	"time"
)

func waitQueueSignal(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("收到 %q，預期 %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("等待 %q 逾時", want)
	}
}

func TestSerialQueueSerializesAndCoalesces(t *testing.T) {
	release := make(chan struct{})
	events := make(chan string, 16)
	q := &serialQueue{logf: func(string, ...any) {}}

	q.submit("a", func() {
		events <- "a:start"
		<-release
		events <- "a:done"
	})
	waitQueueSignal(t, events, "a:start")

	// a 還在跑：b 觸發兩次（同名排隊合併）、c 觸發一次；都不應提前開始。
	q.submit("b", func() {
		events <- "b:start"
		events <- "b:done"
	})
	q.submit("b", func() { events <- "b:again" })
	q.submit("c", func() {
		events <- "c:start"
		events <- "c:done"
	})

	select {
	case ev := <-events:
		t.Fatalf("a 尚未結束就出現事件 %q", ev)
	case <-time.After(80 * time.Millisecond):
	}

	close(release)
	waitQueueSignal(t, events, "a:done")
	waitQueueSignal(t, events, "b:start")
	waitQueueSignal(t, events, "b:done")
	waitQueueSignal(t, events, "c:start")
	waitQueueSignal(t, events, "c:done")

	// 合併的 b 不應再跑一次；佇列排空後要能再接新工作。
	select {
	case ev := <-events:
		t.Fatalf("不應再有事件，收到 %q", ev)
	case <-time.After(80 * time.Millisecond):
	}
	q.submit("d", func() { events <- "d:done" })
	waitQueueSignal(t, events, "d:done")
}

func TestSerialQueueSameNameWhileRunningRunsAgain(t *testing.T) {
	release := make(chan struct{})
	events := make(chan string, 16)
	q := &serialQueue{}

	q.submit("x", func() {
		events <- "x1:start"
		<-release
		events <- "x1:done"
	})
	waitQueueSignal(t, events, "x1:start")

	// 同名工作「正在執行」（不在佇列中）時再次觸發：不能直接丟掉，要排隊再跑一次。
	q.submit("x", func() { events <- "x2:done" })
	q.submit("x", func() { events <- "x3:done" }) // 已排隊中 → 合併進 x2

	close(release)
	waitQueueSignal(t, events, "x1:done")
	waitQueueSignal(t, events, "x2:done")
	select {
	case ev := <-events:
		t.Fatalf("不應再有事件，收到 %q", ev)
	case <-time.After(80 * time.Millisecond):
	}
}
