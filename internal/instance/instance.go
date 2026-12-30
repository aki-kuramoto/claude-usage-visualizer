// Package instance keeps two copies of the application from running on the
// same directory of settings and records, on every OS and both with and
// without a window.
//
// The running copy holds a lock of the operating system on a file in that
// directory. The system lets go of it when the process ends, however it
// ends, so a crash never leaves a lock behind; the file itself stays, and
// its being there means nothing. What the running copy says about itself is
// written in the file, for the copy that finds it locked.
package instance

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Info is what the running copy says about itself.
type Info struct {
	PID int `json:"pid"`
	// Headless is whether it runs without a window.
	Headless bool `json:"headless"`
	// Name is what it can be asked by to show its window.
	Name string `json:"name"`
	// Ending is whether it is about to end.
	Ending bool `json:"ending"`
}

// Lock is held by the running copy. Its methods may be called on nil, for a
// copy that runs without one.
type Lock struct {
	f    *os.File
	info Info
}

const (
	// infoSize is what Info is padded to with spaces, so that each write
	// covers the one before.
	infoSize = 512
	// settle is how long Acquire tries when the file is locked: another
	// copy may just be looking (see Running).
	settle = 300 * time.Millisecond
	poll   = 10 * time.Millisecond
)

// errLocked is what tryLock returns when another process has the lock.
var errLocked = errors.New("locked by another process")

// EndingWait is how long Running waits for a copy that is about to end.
var EndingWait = 10 * time.Second

// Running looks whether a copy runs, without keeping the lock: it returns
// what that copy says about itself, or nil when none runs. When that copy is
// about to end, it waits for it. An error means that it could not find out.
//
// It takes the lock shared, so that copies that only look never see each
// other.
func Running(path string) (*Info, error) {
	for end := time.Now().Add(EndingWait); ; time.Sleep(poll) {
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		err = tryLock(f, false)
		if err != errLocked {
			f.Close() // which lets go of the lock
			return nil, err
		}
		in := read(f)
		f.Close()
		if !in.Ending || time.Now().After(end) {
			return &in, nil
		}
	}
}

// Acquire takes the lock and keeps it until Release, or the end of the
// process. When another copy holds it, it returns that copy's Info instead.
// An error means that there can be no lock here (a file system without
// locks, a directory that cannot be written to).
func Acquire(path string, me Info) (*Lock, *Info, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, nil, err
	}
	for end := time.Now().Add(settle); ; time.Sleep(poll) {
		if err = tryLock(f, true); err != errLocked || time.Now().After(end) {
			break
		}
	}
	if err == errLocked {
		in := read(f)
		f.Close()
		return nil, &in, nil
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	me.PID, me.Ending = os.Getpid(), false
	l := &Lock{f: f, info: me}
	// The lock holds even if this cannot be written; the other copy then
	// only cannot say which process has it.
	l.write()
	return l, nil, nil
}

// SetEnding says that this copy is about to end, so that one started
// meanwhile waits for it rather than give up.
func (l *Lock) SetEnding() {
	if l != nil {
		l.info.Ending = true
		l.write()
	}
}

// Release lets go of the lock.
func (l *Lock) Release() {
	if l != nil {
		l.f.Close()
	}
}

func (l *Lock) write() error {
	data, err := json.Marshal(l.info)
	if err != nil {
		return err
	}
	for len(data) < infoSize-1 {
		data = append(data, ' ')
	}
	_, err = l.f.WriteAt(append(data, '\n'), 0)
	return err
}

// read reads what the holder wrote. It may have locked the file only just
// now, and not have written yet.
func read(f *os.File) Info {
	for i := 0; ; i++ {
		var in Info
		data := make([]byte, infoSize)
		n, _ := f.ReadAt(data, 0)
		if err := json.Unmarshal(data[:n], &in); err == nil || i == 10 {
			return in
		}
		time.Sleep(poll)
	}
}
