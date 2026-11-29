package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"

	"github.com/looptender/looptender/internal/state"
)

var errUpgradeProfileUnsupported = errors.New("direct profiles only")

const upgradeScopeMax = 64 << 10
const upgradeArtifactMax = 128 << 20

type upgradeProfile struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	Executable       string `json:"executable"`
	Config           string `json:"config"`
	WorkingDirectory string `json:"workingDirectory"`
	StandardRoutes   string `json:"standardRoutes"`
}
type upgradeScope struct {
	Version  int              `json:"version"`
	Profiles []upgradeProfile `json:"profiles"`
}
type upgradeArtifact struct {
	Path   upgradePath
	SHA256 string
}
type upgradeScopeObservation struct {
	Descriptor    upgradePath
	SHA256        string
	Profiles      []upgradeProfile
	Artifacts     []upgradeArtifact
	StartupFile   upgradeIdentity
	StartupSHA256 string
}

// This is a retained startup-file observation, not proof of kernel-loaded code.
// The actual parser runs in this process. Equality with selected files is useful
// only under the operator's explicit controlled-launch/stability premise.
func upgradeStartupObservation() (upgradeIdentity, string, error) {
	image := processExecutableImage
	if image == nil {
		return upgradeIdentity{}, "", errMemoryUpgrade
	}
	reader, err := image.OpenReader()
	if err != nil {
		return upgradeIdentity{}, "", errMemoryUpgrade
	}
	st, err := reader.Stat()
	if err != nil {
		return upgradeIdentity{}, "", errMemoryUpgrade
	}
	id, err := upgradeID(st)
	if err != nil {
		return upgradeIdentity{}, "", errMemoryUpgrade
	}
	return id, image.Digest(), nil
}

func observeUpgradeScope(ctx context.Context, path, target, standard string, ops upgradeFileOps, startup func() (upgradeIdentity, string, error)) (upgradeScopeObservation, error) {
	out := upgradeScopeObservation{}
	p, err := inspectUpgradePath(path, true)
	if err != nil {
		return out, errMemoryUpgrade
	}
	raw, id, err := upgradeRead(p.Path, upgradeScopeMax, p.Target, ops)
	if err != nil || id != p.Target || memoryJSON(raw) != nil {
		return out, errMemoryUpgrade
	}
	var scope upgradeScope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&scope) != nil || scope.Version != 1 || len(scope.Profiles) < 1 || len(scope.Profiles) > 16 {
		return out, errMemoryUpgrade
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return out, errMemoryUpgrade
	}
	// encoding/json accepts case-insensitive fields. Require exact field names by
	// round-tripping the decoded object shape, without allowing verdict extras.
	var supplied, normalized any
	_ = json.Unmarshal(raw, &supplied)
	encoded, _ := json.Marshal(scope)
	_ = json.Unmarshal(encoded, &normalized)
	if !reflect.DeepEqual(supplied, normalized) {
		return out, errMemoryUpgrade
	}
	out.Descriptor = p
	out.SHA256 = upgradeHash(raw)
	out.Profiles = scope.Profiles
	for _, profile := range scope.Profiles {
		if profile.Kind != "direct" {
			return out, errUpgradeProfileUnsupported
		}
	}
	out.StartupFile, out.StartupSHA256, err = startup()
	if err != nil || len(out.StartupSHA256) != 64 {
		return out, errMemoryUpgrade
	}
	seen := map[string]bool{}
	hashed := map[state.FileIdentity]string{}
	for _, profile := range scope.Profiles {
		if ctx.Err() != nil {
			return out, errMemoryUpgrade
		}
		if !inventoryText(profile.ID, 128) || seen[profile.ID] || profile.Kind != "direct" || profile.Config != target || profile.StandardRoutes != standard || !inventoryPath(profile.WorkingDirectory) {
			return out, errMemoryUpgrade
		}
		seen[profile.ID] = true
		// A cwd is selection metadata, not a directory to enumerate or execute in.
		artifact, err := inspectUpgradePath(profile.Executable, false)
		if err != nil {
			return out, errMemoryUpgrade
		}
		uid, known := memoryCurrentUID()
		executable := artifact.Target.Mode.Perm()&0001 != 0
		if artifact.Target.UID == uid {
			executable = artifact.Target.Mode.Perm()&0100 != 0
		}
		if !known || !executable {
			return out, errMemoryUpgrade
		}
		sum, ok := hashed[artifact.Target.File]
		if !ok {
			b, id, err := upgradeRead(artifact.Path, upgradeArtifactMax, artifact.Target, ops)
			if err != nil || id != artifact.Target {
				return out, errMemoryUpgrade
			}
			sum = upgradeHash(b)
			hashed[id.File] = sum
		}
		if sum != out.StartupSHA256 || !artifact.current(false) {
			return out, errMemoryUpgrade
		}
		out.Artifacts = append(out.Artifacts, upgradeArtifact{artifact, sum})
	}
	if !p.current(true) {
		return out, errMemoryUpgrade
	}
	return out, nil
}
