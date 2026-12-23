package config

func LoadReviewed(path string, reviewed map[SourceKind][]byte) (*Config, error) {
	options := CaptureOptions{}
	if routes, err := StandardRoutesPath(); err == nil {
		options.StandardRoutesPath = routes
	}
	captured, err := loadCaptured(path, options, func(kind SourceKind, path string, limit int64) ([]byte, error) {
		if raw, ok := reviewed[kind]; ok {
			return raw, nil
		}
		return readConfigCapture(kind, path, limit)
	})
	if err != nil {
		return nil, err
	}
	captured.Config.Loop.OwnerTiming = ownerTiming()
	return captured.Config, nil
}
