package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/awebai/aw/aweb/awconfig"
	"github.com/awebai/aw/aweb/internal/atomicfile"
	"github.com/awebai/aw/aweb/internal/wake"
)

// The agents of a directory ask the servers that its link reports to for the
// pictures of their mail (mail_pictures.go). The link says which servers those
// are in a file of its user's state, and holds a lock beside it for as long as
// it runs: what a killed link left behind says nothing.

// appLinkRecord is the path of that file, less its ending, for the link of dir.
// machineRoot is the machine's home, a closed directory: the file is beside it.
func appLinkRecord(machineRoot, dir string) (string, error) {
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(machineRoot), "app-link", wake.HomeKey(canonical)), nil
}

// errAppLinkRuns says that another link of the directory holds its record.
var errAppLinkRuns = errors.New("another link of this directory runs, and its servers are the ones that are asked for pictures")

// holdAppLinkRecord says that apps are the servers of the link of dir, until
// release.
func holdAppLinkRecord(machineRoot, dir string, apps []string) (release func(), err error) {
	record, err := appLinkRecord(machineRoot, dir)
	if err != nil {
		return nil, err
	}
	lock, err := awconfig.TryLockExclusive(record + ".lock")
	// A reader holds it for a moment.
	for tries := 0; errors.Is(err, awconfig.ErrLockUnavailable) && tries < 10; tries++ {
		time.Sleep(50 * time.Millisecond)
		lock, err = awconfig.TryLockExclusive(record + ".lock")
	}
	if errors.Is(err, awconfig.ErrLockUnavailable) {
		return nil, errAppLinkRuns
	} else if err != nil {
		return nil, err
	}
	data, err := json.Marshal(apps)
	if err == nil {
		err = atomicfile.Write(record+".json", data, 0o600)
	}
	if err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return func() {
		_ = os.Remove(record + ".json")
		_ = lock.Close()
	}, nil
}

// linkedApps is the servers that the link of dir reports to, none when no link
// of it runs.
func linkedApps(machineRoot, dir string) ([]string, error) {
	record, err := appLinkRecord(machineRoot, dir)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(record + ".lock"); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if lock, err := awconfig.TryLockShared(record + ".lock"); err == nil {
		return nil, lock.Close()
	} else if !errors.Is(err, awconfig.ErrLockUnavailable) {
		return nil, err
	}
	data, err := os.ReadFile(record + ".json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var apps []string
	return apps, json.Unmarshal(data, &apps)
}
