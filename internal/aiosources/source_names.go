package aiosources

// sourceNames is for presentation only and must not be modified.
func (s *serviceRuntime) sourceNames() map[string]string {
	if s.sources == nil {
		return nil
	}
	return s.sources.Names()
}
