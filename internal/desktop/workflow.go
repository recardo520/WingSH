package desktop

import (
	"wingsh/internal/core"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func (s *Service) RespondConnectRequest(id, decision string) (protocol.ConnectRequestResult, error) {
	return s.core.RespondConnectRequest(id, decision)
}
func (s *Service) TestHostConnection(in core.HostInput) (protocol.TestConnectionResult, error) {
	return s.core.TestHostConnection(in)
}
func (s *Service) ConnectionTest(id string) (protocol.TestConnectionResult, error) {
	return s.core.ConnectionTest(id)
}
func (s *Service) CancelHostConnectionTest(id string) error {
	return s.core.CancelHostConnectionTest(id)
}
func (s *Service) ContinueHostConnectionTest(id, host, secret, fingerprint string) (protocol.TestConnectionResult, error) {
	return s.core.ContinueHostConnectionTest(id, host, secret, fingerprint)
}

func (s *Service) TerminalRevokeAI(id string) (protocol.TerminalView, error) {
	return s.core.TerminalRevokeAI(id)
}
func (s *Service) TerminalHumanTakeover(id string, shield bool) (protocol.TerminalView, error) {
	return s.core.TerminalHumanTakeover(id, shield)
}
func (s *Service) TerminalResumeAI(id string) (protocol.TerminalView, error) {
	return s.core.TerminalResumeAI(id)
}

func (s *Service) TerminalSetAIAccess(id, access string) (protocol.TerminalView, error) {
	return s.core.TerminalSetAIAccess(id, access)
}
func (s *Service) RespondTerminalRequest(id, decision string) (protocol.TerminalAttachResult, error) {
	return s.core.RespondTerminalRequest(id, decision)
}
func (s *Service) AddPrivacyAllowFromAlias(alias, host string) (store.AppPrivacy, error) {
	return s.core.AddPrivacyAllowFromAlias(alias, host)
}
func (s *Service) JobOutputSearch(id, query string, after uint64, limit int) (core.OutputSearchPage, error) {
	return s.core.JobOutputSearch(id, query, after, limit)
}
