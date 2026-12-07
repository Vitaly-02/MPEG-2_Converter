package main

import (
	"reflect"
	"testing"
)

func TestProcessLogSeparatesProgressAndDiagnostics(t *testing.T) {
	var got []message
	w := processLog{send: func(m message) { got = append(got, m) }}
	for _, chunk := range []string{
		"[mp4] warning\nfra",
		"me=   23 time=00:00:00.92 speed=2x\rframe=   27 ",
		"time=N/A speed=N/A\rfinal diagnostic",
	} {
		if n, err := w.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("short write: %d, %v", n, err)
		}
	}
	w.flush()
	want := []message{
		{log: "[mp4] warning"},
		{log: "Позиция 00:00:00.92  ·  Скорость 2x", stats: true},
		{log: "final diagnostic"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
