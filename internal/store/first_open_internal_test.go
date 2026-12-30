package store

// DuringBackup runs during in each Backup once the snapshot is taken, for the tests beside
// this file that need testenv, which this package's own tests cannot import.
func DuringBackup(during func()) { backupCopying = during }
