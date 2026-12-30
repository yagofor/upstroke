package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/paths"
)

func winget() string {
	p := filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", "winget.exe")
	if _, err := os.Lstat(p); err != nil { // an alias: Stat cannot follow it
		return ""
	}
	return p
}

func system32() string {
	if dir, err := windows.GetSystemDirectory(); err == nil {
		return dir
	}
	return `C:\Windows\System32`
}

func powershell() string {
	return filepath.Join(system32(), "WindowsPowerShell", "v1.0", "powershell.exe")
}

func systemPath() string {
	d := system32()
	return strings.Join([]string{d, filepath.Dir(d), filepath.Join(d, "Wbem"), filepath.Dir(powershell())}, ";")
}

// ErrWebView means that the page component is missing and could not be added.
var ErrWebView = errors.New("webview")

const (
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + brand.ID
	runKey       = `Software\Microsoft\Windows\CurrentVersion\Run`
)

// Launcher is the program that shortcuts point to. It never moves.
func Launcher() string { return filepath.Join(paths.Program(), paths.Exe(brand.ID)) }

func shortcut() (string, error) {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	return filepath.Join(dir, brand.Name+".lnk"), err
}

// Install puts the package inside setup in place for the current user. It
// asks nothing, needs no administrator, and can be run again to repair.
// The app must not be running.
func Install(ctx context.Context, setup string) error {
	if err := webview(ctx); err != nil {
		return fmt.Errorf("%w: %v", ErrWebView, err)
	}
	s := Slots()
	if err := s.Install(ctx, brand.Version, setup, true); err != nil {
		return err
	}
	// The launcher that is there can bring the old version back, so it is only
	// replaced by a program that starts.
	exe := filepath.Join(s.Version(brand.Version), paths.Exe(brand.ID))
	check := exec.CommandContext(ctx, exe, "works")
	check.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := check.Run(); err != nil {
		return fmt.Errorf("the new version does not start: %w", err)
	}
	if err := RefreshLauncher(s.Version(brand.Version)); err != nil {
		return err
	}
	link, err := shortcut()
	if err != nil {
		return err
	}
	if err := writeShortcut(link, Launcher(), brand.Name); err != nil {
		return err
	}
	return register(s.Version(brand.Version))
}

// RefreshLauncher copies the program of a version to the launcher's place if
// it differs. Called by setup, and by an updated version once it has proved
// that it works.
func RefreshLauncher(version string) error {
	from, to := filepath.Join(version, paths.Exe(brand.ID)), Launcher()
	want, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if have, err := os.ReadFile(to); err == nil && string(have) == string(want) {
		return nil
	}
	for range 3 { // one step: there is always a launcher
		if err = fsx.WriteAtomic(to, want, 0o755); err == nil {
			_ = os.Remove(to + ".old")
			return nil
		}
		time.Sleep(500 * time.Millisecond) // it may still be ending
	}
	// A running program can be renamed but not replaced. The new one lies ready
	// next to it, so that only two renames are left.
	fresh, old := to+".new", to+".old"
	if err := fsx.WriteAtomic(fresh, want, 0o755); err != nil {
		return err
	}
	_ = os.Remove(old)
	if err := os.Rename(to, old); err != nil {
		return err
	}
	if err := os.Rename(fresh, to); err != nil {
		return errors.Join(err, os.Rename(old, to))
	}
	_ = os.Remove(old)
	return nil
}

func register(version string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	exe := Launcher()
	for name, v := range map[string]string{"DisplayName": brand.Name, "DisplayVersion": brand.Version, "Publisher": brand.Publisher,
		"DisplayIcon": exe, "InstallLocation": paths.Program(), "UninstallString": `"` + exe + `" uninstall`,
		"QuietUninstallString": `"` + exe + `" uninstall --quiet`,
		"URLInfoAbout":         "https://github.com/" + brand.RepoOwner + "/" + brand.RepoName} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	var size int64
	_ = filepath.WalkDir(version, func(_ string, d os.DirEntry, err error) error {
		if err == nil {
			if fi, err := d.Info(); err == nil && !d.IsDir() {
				size += fi.Size()
			}
		}
		return nil
	})
	return k.SetDWordValue("EstimatedSize", uint32(size/1024))
}

// NoteVersion updates the version in the Windows list of apps after an update.
func NoteVersion(version string) { _ = register(version) }

// Autostart adds or removes the start with Windows. It does nothing for a
// copy that was not installed.
func Autostart(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(brand.ID); !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	if _, err := os.Stat(Launcher()); err != nil {
		return nil
	}
	return k.SetStringValue(brand.ID, `"`+Launcher()+`" background`)
}

// Remove takes the app off the computer. The app must not be running. The
// conversations and settings go only if data is true.
func Remove(data bool) error {
	_ = Autostart(false)
	if link, err := shortcut(); err == nil {
		_ = os.Remove(link)
	}
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallKey)
	dir := paths.Program()
	// Windows does not delete a running program, but lets it be moved. The
	// moved file waits in the temporary folder, which Windows cleans.
	if self, err := os.Executable(); err == nil && strings.HasPrefix(strings.ToLower(self), strings.ToLower(filepath.Clean(dir))+`\`) {
		if tmp, err := os.MkdirTemp("", brand.ID+"-removed-"); err == nil {
			_ = os.Rename(self, filepath.Join(tmp, "removed.exe"))
		}
	}
	// Nor does it delete the folder that a program works in.
	_ = os.Chdir(os.TempDir())
	err := retry(func() error { return removeOwn(dir) })
	if data {
		if derr := retry(func() error { return os.RemoveAll(paths.Data()) }); err == nil {
			err = derr
		}
		_ = os.Remove(filepath.Dir(paths.Data())) // only if nothing else is in it
	}
	return err
}

// removeOwn deletes what the app has put into its program folder, and the
// folder itself if nothing else is in it.
func removeOwn(dir string) error {
	exe := paths.Exe(brand.ID)
	own := []string{filepath.Join(dir, "versions"), filepath.Join(dir, "slots.json"), filepath.Join(dir, exe), filepath.Join(dir, exe+".old"), filepath.Join(dir, exe+".new")}
	for _, half := range []string{".slots.json.*", "." + exe + ".*"} { // a write that was cut off
		found, _ := filepath.Glob(filepath.Join(dir, half))
		own = append(own, found...)
	}
	for _, p := range own {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	_ = os.Remove(dir)
	return nil
}

func retry(f func() error) (err error) {
	for range 20 {
		if err = f(); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

// HasWebView tells whether Windows has the component that shows the page.
func HasWebView() bool {
	v, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	return err == nil && v != ""
}

// Microsoft's own address for the small WebView2 installer.
const webviewURL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"

func webview(ctx context.Context) error {
	if HasWebView() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", brand.ID+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "webview2.exe")
	if err := fetch(ctx, webviewURL, file, ""); err != nil { // checked by its signature
		return err
	}
	if err := SignedBy(file, "Microsoft Corporation"); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, file, "/silent", "/install")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	err = cmd.Run()
	if HasWebView() {
		return nil
	}
	if err == nil {
		err = errors.New("not found after its installation")
	}
	return err
}

// SignedBy checks that Windows trusts the file's signature and that it
// belongs to the named company.
func SignedBy(file, company string) error {
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	data := &windows.WinTrustData{
		Size: uint32(unsafe.Sizeof(windows.WinTrustData{})), UIChoice: windows.WTD_UI_NONE,
		RevocationChecks: windows.WTD_REVOKE_WHOLECHAIN, UnionChoice: windows.WTD_CHOICE_FILE, StateAction: windows.WTD_STATEACTION_VERIFY,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&windows.WinTrustFileInfo{
			Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: name}),
	}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data)
	if err != nil {
		return fmt.Errorf("signature: %w", err)
	}
	var store, msg windows.Handle
	err = windows.CryptQueryObject(windows.CERT_QUERY_OBJECT_FILE, unsafe.Pointer(name),
		windows.CERT_QUERY_CONTENT_FLAG_PKCS7_SIGNED_EMBED, windows.CERT_QUERY_FORMAT_FLAG_BINARY, 0, nil, nil, nil, &store, &msg, nil)
	if err != nil {
		return err
	}
	defer windows.CertCloseStore(store, 0)
	info, err := signer(msg)
	if err != nil {
		return err
	}
	cert, err := windows.CertFindCertificateInStore(store, windows.X509_ASN_ENCODING|windows.PKCS_7_ASN_ENCODING, 0,
		windows.CERT_FIND_SUBJECT_CERT, unsafe.Pointer(info), nil)
	if err != nil {
		return err
	}
	defer windows.CertFreeCertificateContext(cert)
	buf := make([]uint16, 256)
	windows.CertGetNameString(cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &buf[0], uint32(len(buf)))
	if got := windows.UTF16ToString(buf); got != company {
		return fmt.Errorf("signed by %q", got)
	}
	return nil
}

var (
	crypt32     = windows.NewLazySystemDLL("crypt32.dll")
	msgGetParam = crypt32.NewProc("CryptMsgGetParam")
	msgClose    = crypt32.NewProc("CryptMsgClose")
)

// signer reads which certificate made the signature (CERT_INFO with issuer
// and serial number), as the store holds the whole chain.
func signer(msg windows.Handle) (*windows.CertInfo, error) {
	defer msgClose.Call(uintptr(msg))
	const signerCertInfo = 7 // CMSG_SIGNER_CERT_INFO_PARAM
	var n uint32
	r, _, err := msgGetParam.Call(uintptr(msg), signerCertInfo, 0, 0, uintptr(unsafe.Pointer(&n)))
	if r == 0 || n < uint32(unsafe.Sizeof(windows.CertInfo{})) {
		return nil, fmt.Errorf("signer: %w", err)
	}
	buf := make([]uint64, n/8+1)
	r, _, err = msgGetParam.Call(uintptr(msg), signerCertInfo, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return nil, fmt.Errorf("signer: %w", err)
	}
	return (*windows.CertInfo)(unsafe.Pointer(&buf[0])), nil
}

// fetch downloads a small file over https without leaving the named host.
func fetch(ctx context.Context, address, file, host string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	c := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 5 || (host != "" && r.URL.Hostname() != host) {
			return errors.New("unexpected redirect")
		}
		return nil
	}}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(res.Body, 50<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
