// Package brand holds everything that changes when the product is named.
// No other package may spell out the product name, the repository or a key.
package brand

const (
	// Name is shown to people.
	Name = "Upstroke"
	// ID is used for folders, file names, the pipe and the registry.
	// Lowercase ASCII letters and digits only.
	ID = "upstroke"
	// Publisher appears in the Windows list of installed apps.
	Publisher = "Upstroke contributors"

	// Repo is the public GitHub repository that updates come from.
	RepoOwner = "yagofor"
	RepoName  = "upstroke"
)

// UpdateKeys are the ed25519 public keys (base64) that may sign a release.
// Two slots, so that a key can be replaced without stranding installed copies:
// ship the new key in the second slot first, then start signing with it.
var UpdateKeys = []string{"j7+MJ532aMraDM/N4xfSrSj63oVhVa4nX0IDmQTffY4="}

// Version is set at build time: -ldflags "-X github.com/yagofor/upstroke/internal/brand.Version=1.2.3".
var Version = "0.0.0"

// DiagnosticsURL receives test reports, only after the user agrees. Empty
// means that sending is not available in this build.
var DiagnosticsURL = ""
