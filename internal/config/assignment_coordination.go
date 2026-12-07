package config

type AssignmentCoordination struct {
	Enabled        bool     `yaml:"enabled"`
	MaxEvidenceAge Duration `yaml:"max_evidence_age,omitempty"`
}
