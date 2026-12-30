package store

// changeTime is not known on Windows: os.Lstat does not give it.
func changeTime(string) (at int64, known bool) { return 0, false }
