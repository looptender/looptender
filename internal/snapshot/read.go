package snapshot

func ReadFile(path string) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadWithin(f, path, MaxRecordBytes)
}

func ReadRecord(path string) ([]byte, error) {
	f, err := OpenRecord(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadWithin(f, path, MaxRecordBytes)
}
