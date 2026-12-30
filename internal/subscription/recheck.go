package subscription

import (
	"errors"
	"strings"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

type RecheckTarget struct {
	Node
	Profile *nodeprofile.WSNode
}

// RecheckTargets snapshots one published version before any network work starts.
func (s *Service) RecheckTargets() (int, []RecheckTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, nil, errors.New("本机订阅已关闭")
	}
	if err := s.refresh(); err != nil {
		return 0, nil, err
	}
	targets := make([]RecheckTarget, len(s.current.entries))
	for i, entry := range s.current.entries {
		targets[i].Node = entry.node
		if entry.ws == nil {
			targets[i].Label = ""
			continue
		}
		profile := *entry.ws
		targets[i].Profile = &profile
		if strings.Contains(targets[i].Label, profile.Credential) {
			targets[i].Label = ""
		}
	}
	return s.current.version, targets, nil
}
