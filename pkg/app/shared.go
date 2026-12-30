package app

import (
	"os"

	"github.com/Zker67/pro-memory/internal/nativememory"
	"github.com/Zker67/pro-memory/internal/shared"
)

type NativeLocationHints = nativememory.Locations

func AutomaticNativeSource(g SharedGrant) bool { return shared.AutomaticSource(g.ID) }

// NativeSourceCanWrite is a cheap hint. The editor rechecks each actual document.
func NativeSourceCanWrite(g SharedGrant) bool { return nativememory.CanWriteSource(g) }

// NativeLocations supplies optional path hints to the trusted local picker.
// No client directory enumeration or permission change occurs here.
func NativeLocations(agent, root string) NativeLocationHints {
	home, _ := os.UserHomeDir()
	return nativememory.SuggestedLocations(agent, home, root)
}

type (
	SharedSourceInput    = shared.SourceInput
	SharedCandidate      = shared.Candidate
	SharedDiscoveryInput = shared.DiscoveryInput
	SharedDiscoveryPage  = shared.DiscoveryPage
	SharedEditInput      = shared.EditInput
	SharedEditResult     = shared.EditResult
	SharedEditBackup     = shared.EditBackup
	SharedBackupInput    = shared.BackupInput
	SharedBackupPage     = shared.BackupPage
	SharedAdoptInput     = shared.AdoptInput
	SharedMemory         = shared.Service
	SharedProfilePage    = shared.ProfilePage
	SharedSearchInput    = shared.SearchInput
	SharedEntry          = shared.Entry
	SharedFactPage       = shared.FactPage
	SharedGrant          = shared.Grant
	SharedSettings       = shared.Settings
	SharedSource         = shared.Source
	SharedSourcePage     = shared.SourcePage
	SharedNativeInput    = shared.NativeInput
	SharedReadInput      = shared.ReadInput
	SharedNativePage     = shared.NativePage
	SharedNativeItem     = shared.NativeItem
	SharedNativeDetail   = shared.NativeDetail
	SharedSuggestInput   = shared.SuggestInput
	SharedReceipt        = shared.Receipt
	SharedProposal       = shared.Proposal
	SharedProposalPage   = shared.ProposalPage
)

// Shared binds an explicit workspace. An empty selection must not make the
// GUI process's working directory the user's active project.
func (s *Service) Shared(dir string) (*SharedMemory, error) {
	if dir == "" {
		return shared.Global(s.home).WithDiscoveryHome(s.discoveryHome), nil
	}
	client, err := shared.New(s.home, dir)
	if err != nil {
		return nil, err
	}
	return client.WithDiscoveryHome(s.discoveryHome), nil
}
