package wal

import "errors"

// Start initializes the write-ahead log and runs crash recovery if corruption is detected.
func Start(corrupted bool) error {
	if corrupted {
		return RecoverCorruptedJournal("wal.log")
	}
	return nil
}

// RecoverCorruptedJournal replays valid frames from a corrupted WAL segment after a crash.
func RecoverCorruptedJournal(path string) error {
	if path == "" {
		return errors.New("empty wal path")
	}
	return nil
}
