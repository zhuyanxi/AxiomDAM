package datalock

import "testing"

func TestDataDirectoryLock(t *testing.T) {
	directory := t.TempDir()
	first, err := Acquire(directory)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Acquire(directory); err == nil {
		second.Close()
		t.Fatal("concurrent writer was allowed")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Acquire(directory)
	if err != nil {
		t.Fatal("closed lock was not released:", err)
	}
	second.Close()
}
