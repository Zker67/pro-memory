package app

// Fact returns the fact id (full id), whatever its status.
func (s *Service) Fact(id string) (Fact, error) { return s.st.GetFact(id) }
