//go:build windows

package harness

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUserenv                                    = windows.NewLazySystemDLL("userenv.dll")
	procCreateAppContainerProfile                 = modUserenv.NewProc("CreateAppContainerProfile")
	procDeriveAppContainerSidFromAppContainerName = modUserenv.NewProc("DeriveAppContainerSidFromAppContainerName")

	modAdvapi32             = windows.NewLazySystemDLL("advapi32.dll")
	procCreateRestrictedTok = modAdvapi32.NewProc("CreateRestrictedToken")
	procSetEntriesInAclW    = modAdvapi32.NewProc("SetEntriesInAclW")
)

const (
	// HRESULT_FROM_WIN32(ERROR_ALREADY_EXISTS) = 0x800700B7
	hresultAlreadyExists = 0x800700B7

	procThreadAttributeSecurityCapabilities = 0x00020009
	procThreadAttributeHandleList           = 0x00020002

	disableMaxPrivilege = 0x1

	maxPythonOutputBytes = 256 * 1024 // 256 KiB output cap
)

// securityCapabilities mirrors Win32 SECURITY_CAPABILITIES.
type securityCapabilities struct {
	AppContainerSid *windows.SID
	Capabilities    *windows.SIDAndAttributes
	CapabilityCount uint32
	Reserved        uint32
}

var (
	sandboxProfileSanitizer = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
	// Serializes the Restricted-Token fallback so at most one bot workspace holds the
	// ephemeral LogonSID ACE at any instant, guaranteeing strict cross-bot isolation.
	restrictedTokenMu sync.Mutex
)

func appContainerProfileName(botID string) string {
	clean := sandboxProfileSanitizer.ReplaceAllString(strings.TrimSpace(botID), "-")
	clean = strings.Trim(clean, "-.")
	if clean == "" {
		clean = "default"
	}
	if len(clean) > 36 {
		clean = clean[:36]
	}
	return "tiamat.sandbox." + clean
}

// getOrCreateAppContainerSID creates (or derives if already present) a per-bot
// Windows AppContainer SID with zero capabilities (no network, no user-profile access).
func getOrCreateAppContainerSID(profileName string) (*windows.SID, error) {
	namePtr, err := windows.UTF16PtrFromString(profileName)
	if err != nil {
		return nil, err
	}
	dispPtr, err := windows.UTF16PtrFromString("Tiamat Bot Sandbox (" + profileName + ")")
	if err != nil {
		return nil, err
	}
	descPtr, err := windows.UTF16PtrFromString("Isolated AppContainer sandbox for Tiamat Harness run_python tool")
	if err != nil {
		return nil, err
	}

	var sid *windows.SID
	r1, _, _ := procCreateAppContainerProfile.Call(
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(dispPtr)),
		uintptr(unsafe.Pointer(descPtr)),
		0, // pCapabilities = nil (zero capabilities -> no network / no localhost)
		0, // dwCapabilityCount = 0
		uintptr(unsafe.Pointer(&sid)),
	)
	hr := uint32(r1)
	if hr == hresultAlreadyExists {
		r2, _, _ := procDeriveAppContainerSidFromAppContainerName.Call(
			uintptr(unsafe.Pointer(namePtr)),
			uintptr(unsafe.Pointer(&sid)),
		)
		if uint32(r2) != 0 {
			return nil, fmt.Errorf("DeriveAppContainerSidFromAppContainerName failed: HRESULT 0x%08x", uint32(r2))
		}
		return sid, nil
	}
	if hr != 0 {
		return nil, fmt.Errorf("CreateAppContainerProfile failed: HRESULT 0x%08x", hr)
	}
	return sid, nil
}

// modifyDirectoryACL applies GRANT_ACCESS or REVOKE_ACCESS for sid on dirPath without disturbing other ACEs.
func modifyDirectoryACL(dirPath string, sid *windows.SID, mode windows.ACCESS_MODE, accessMask windows.ACCESS_MASK) error {
	sd, err := windows.GetNamedSecurityInfo(
		dirPath,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return err
	}
	oldDACL, _, err := sd.DACL()
	if err != nil {
		return err
	}

	ea := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: accessMask,
			AccessMode:        mode,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_UNKNOWN,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		},
	}

	var newDACL *windows.ACL
	r1, _, _ := procSetEntriesInAclW.Call(
		uintptr(len(ea)),
		uintptr(unsafe.Pointer(&ea[0])),
		uintptr(unsafe.Pointer(oldDACL)),
		uintptr(unsafe.Pointer(&newDACL)),
	)
	if r1 != 0 {
		return syscall.Errno(r1)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(newDACL)))

	return windows.SetNamedSecurityInfo(
		dirPath,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION,
		nil,
		nil,
		newDACL,
		nil,
	)
}

func grantDirectoryACL(dirPath string, sid *windows.SID, accessMask windows.ACCESS_MASK) error {
	return modifyDirectoryACL(dirPath, sid, windows.GRANT_ACCESS, accessMask)
}

func revokeDirectoryACL(dirPath string, sid *windows.SID) error {
	return modifyDirectoryACL(dirPath, sid, windows.REVOKE_ACCESS, 0)
}

// setLowIntegrityLabel sets the Low Mandatory Integrity Label (S-1-16-4096) on dirPath (inherited)
// so a Low-IL restricted token can write inside dirPath while being blocked from writing anywhere else.
func setLowIntegrityLabel(dirPath string) error {
	sd, err := windows.SecurityDescriptorFromString("S:(ML;OICI;NW;;;LW)")
	if err != nil {
		return err
	}
	sacl, _, err := sd.SACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(
		dirPath,
		windows.SE_FILE_OBJECT,
		windows.LABEL_SECURITY_INFORMATION,
		nil,
		nil,
		nil,
		sacl,
	)
}

// hasAllAppPackagesRead checks whether dirPath's DACL already grants ALL APPLICATION PACKAGES (S-1-15-2-1).
func hasAllAppPackagesRead(dirPath string) bool {
	appPkgSID, err := windows.StringToSid("S-1-15-2-1")
	if err != nil {
		return false
	}
	sd, err := windows.GetNamedSecurityInfo(
		dirPath,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return false
	}
	sddl := sd.String()
	return strings.Contains(sddl, "AC)") || strings.Contains(sddl, appPkgSID.String())
}

func buildUTF16EnvBlock(env []string) *uint16 {
	var buf []uint16
	for _, kv := range env {
		u, err := windows.UTF16FromString(kv)
		if err != nil {
			continue
		}
		buf = append(buf, u...)
	}
	buf = append(buf, 0)
	return &buf[0]
}

func buildSandboxEnv(pyDir, absWorkDir string) *uint16 {
	sysRoot := os.Getenv("SYSTEMROOT")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	sysDrive := os.Getenv("SystemDrive")
	if sysDrive == "" {
		sysDrive = "C:"
	}
	env := []string{
		"APPDATA=" + absWorkDir,
		"COMSPEC=" + filepath.Join(sysRoot, "System32", "cmd.exe"),
		"HOME=" + absWorkDir,
		"LOCALAPPDATA=" + absWorkDir,
		"PATH=" + pyDir + ";" + filepath.Join(sysRoot, "System32"),
		"PYTHONDONTWRITEBYTECODE=1",
		"PYTHONUTF8=1",
		"SystemDrive=" + sysDrive,
		"SystemRoot=" + sysRoot,
		"TEMP=" + absWorkDir,
		"TMP=" + absWorkDir,
		"USERPROFILE=" + absWorkDir,
		"windir=" + sysRoot,
	}
	return buildUTF16EnvBlock(env)
}

// runPythonSandboxed executes Python inside a kernel-enforced Windows sandbox:
//  1. Primary: per-bot Windows AppContainer (zero network, zero profile/system-user access, per-bot SID)
//     when Python's install directory is readable by AppContainer.
//  2. Fallback (for system-owned C:\Python3xx installs lacking ALL APPLICATION PACKAGES):
//     Windows Restricted Token with CurrentUserSID & Administrators disabled + Low Integrity Level
//     + ephemeral LogonSID ACL strictly on workDir (revoked immediately on exit).
//     Policy note (F-02): In the Restricted Token fallback, the entire user profile (~/.tiamat,
//     config.yaml, tiamat.db, other bots' files & workspaces) is kernel-denied for both read and write,
//     and Low Integrity Level denies all writes outside workDir; read-only BUILTIN\Users system/public
//     paths remain readable so Python can load its runtime DLLs and stdlib.
func (h *Harness) runPythonSandboxed(ctx context.Context, botID, workDir, pyBin, code string) (string, error) {
	pyPath, err := filepath.Abs(pyBin)
	if err != nil {
		return "", err
	}
	if realPy, err := filepath.EvalSymlinks(pyPath); err == nil {
		pyPath = realPy
	}
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}

	// Refuse to ever run Python inside the harness state root (~/.tiamat) or bots/workspaces parent dirs.
	if h.workspacesDir != "" {
		wsParent := filepath.Dir(filepath.Clean(h.workspacesDir))
		if isSameOrAncestor(absWorkDir, wsParent) || isSameOrAncestor(absWorkDir, filepath.Clean(h.workspacesDir)) {
			return "", fmt.Errorf("refusing to run python in protected harness directory %q", absWorkDir)
		}
	}

	pyDir := filepath.Dir(pyPath)
	profileName := appContainerProfileName(botID)
	sid, acErr := getOrCreateAppContainerSID(profileName)
	if acErr == nil {
		defer windows.FreeSid(sid)
		// AppContainer can run Python cleanly if pyDir already grants ALL APPLICATION PACKAGES
		// or if we can grant read-only access to the bot's AppContainer SID (e.g., per-user Python installs).
		pyReadableInAC := hasAllAppPackagesRead(pyDir) ||
			grantDirectoryACL(pyDir, sid, windows.FILE_GENERIC_READ|windows.FILE_GENERIC_EXECUTE) == nil
		if pyReadableInAC {
			log.Printf("[sandbox] run_python bot=%s mode=appcontainer", botID)
			return runInAppContainer(ctx, sid, absWorkDir, pyPath, pyDir, code)
		}
	}

	log.Printf("[sandbox] run_python bot=%s mode=restricted_token_low_il", botID)
	return runInRestrictedToken(ctx, absWorkDir, pyPath, pyDir, code)
}

func runInAppContainer(ctx context.Context, sid *windows.SID, absWorkDir, pyPath, pyDir, code string) (string, error) {
	const workDirAccess = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.FILE_GENERIC_EXECUTE | windows.DELETE
	if err := grantDirectoryACL(absWorkDir, sid, workDirAccess); err != nil {
		return "", fmt.Errorf("failed to configure workspace sandbox ACL: %w", err)
	}

	readFile, writePipe, nulHandle, err := createSandboxedStdHandles()
	if err != nil {
		return "", err
	}
	defer readFile.Close()
	defer windows.CloseHandle(nulHandle)

	attrList, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		windows.CloseHandle(writePipe)
		return "", fmt.Errorf("NewProcThreadAttributeList: %w", err)
	}
	defer attrList.Delete()

	secCaps := securityCapabilities{
		AppContainerSid: sid,
		Capabilities:    nil,
		CapabilityCount: 0,
	}
	if err := attrList.Update(
		procThreadAttributeSecurityCapabilities,
		unsafe.Pointer(&secCaps),
		unsafe.Sizeof(secCaps),
	); err != nil {
		windows.CloseHandle(writePipe)
		return "", fmt.Errorf("Update SECURITY_CAPABILITIES: %w", err)
	}

	inheritHandles := []windows.Handle{writePipe, nulHandle}
	if err := attrList.Update(
		procThreadAttributeHandleList,
		unsafe.Pointer(&inheritHandles[0]),
		uintptr(len(inheritHandles))*unsafe.Sizeof(inheritHandles[0]),
	); err != nil {
		windows.CloseHandle(writePipe)
		return "", fmt.Errorf("Update HANDLE_LIST: %w", err)
	}

	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	si.StdInput = nulHandle
	si.StdOutput = writePipe
	si.StdErr = writePipe
	si.ProcThreadAttributeList = attrList.List()

	cmdLinePtr, err := windows.UTF16PtrFromString(syscall.EscapeArg(pyPath) + " -I -c " + syscall.EscapeArg(code))
	if err != nil {
		windows.CloseHandle(writePipe)
		return "", err
	}
	workDirPtr, err := windows.UTF16PtrFromString(absWorkDir)
	if err != nil {
		windows.CloseHandle(writePipe)
		return "", err
	}
	envBlock := buildSandboxEnv(pyDir, absWorkDir)

	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	err = windows.CreateProcess(
		nil,
		cmdLinePtr,
		nil,
		nil,
		true,
		flags,
		envBlock,
		workDirPtr,
		&si.StartupInfo,
		&pi,
	)
	runtime.KeepAlive(secCaps)
	runtime.KeepAlive(inheritHandles)
	windows.CloseHandle(writePipe)
	if err != nil {
		return "", fmt.Errorf("sandboxed CreateProcess failed: %w", err)
	}
	return finishSandboxedProcess(ctx, pi, readFile)
}

// buildLowILRestrictedToken creates a restricted copy of the current process token with:
//   - CurrentUserSID and BUILTIN\Administrators disabled (USE_FOR_DENY_ONLY) so ~/.tiamat and the
//     entire user profile return kernel ACCESS_DENIED;
//   - All privileges stripped (DISABLE_MAX_PRIVILEGE);
//   - Integrity level lowered to Low (S-1-16-4096) so writes to any Medium-IL path fail.
//
// It also returns the token's LogonSID so the caller can grant/revoke ephemeral access to workDir only.
func buildLowILRestrictedToken() (windows.Token, *windows.SID, error) {
	var curTok windows.Token
	if err := windows.OpenProcessToken(
		windows.CurrentProcess(),
		windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_DEFAULT,
		&curTok,
	); err != nil {
		return 0, nil, fmt.Errorf("OpenProcessToken: %w", err)
	}
	defer curTok.Close()

	tokUser, err := curTok.GetTokenUser()
	if err != nil {
		return 0, nil, fmt.Errorf("GetTokenUser: %w", err)
	}
	groups, err := curTok.GetTokenGroups()
	if err != nil {
		return 0, nil, fmt.Errorf("GetTokenGroups: %w", err)
	}

	var logonSID *windows.SID
	var disableSIDs []windows.SIDAndAttributes
	disableSIDs = append(disableSIDs, windows.SIDAndAttributes{Sid: tokUser.User.Sid})

	adminSID, _ := windows.StringToSid("S-1-5-32-544")
	for _, g := range groups.AllGroups() {
		if g.Attributes&windows.SE_GROUP_LOGON_ID != 0 {
			logonSID = g.Sid
		}
		if adminSID != nil && g.Sid.Equals(adminSID) {
			disableSIDs = append(disableSIDs, windows.SIDAndAttributes{Sid: g.Sid})
		}
	}
	if logonSID == nil {
		return 0, nil, fmt.Errorf("could not locate LogonSID in process token")
	}

	var restrictedTok windows.Token
	r1, _, callErr := procCreateRestrictedTok.Call(
		uintptr(curTok),
		uintptr(disableMaxPrivilege),
		uintptr(len(disableSIDs)),
		uintptr(unsafe.Pointer(&disableSIDs[0])),
		0, 0, // DeletePrivilegeCount, PrivilegesToDelete
		0, 0, // RestrictedSidCount, SidsToRestrict
		uintptr(unsafe.Pointer(&restrictedTok)),
	)
	if r1 == 0 {
		return 0, nil, fmt.Errorf("CreateRestrictedToken: %w", callErr)
	}

	// Lower integrity level to Low (S-1-16-4096)
	lowILSID, err := windows.StringToSid("S-1-16-4096")
	if err != nil {
		restrictedTok.Close()
		return 0, nil, err
	}
	tml := windows.Tokenmandatorylabel{
		Label: windows.SIDAndAttributes{
			Sid:        lowILSID,
			Attributes: windows.SE_GROUP_INTEGRITY,
		},
	}
	if err := windows.SetTokenInformation(
		restrictedTok,
		windows.TokenIntegrityLevel,
		(*byte)(unsafe.Pointer(&tml)),
		uint32(unsafe.Sizeof(tml))+windows.GetLengthSid(lowILSID),
	); err != nil {
		restrictedTok.Close()
		return 0, nil, fmt.Errorf("SetTokenInformation(LowIL): %w", err)
	}

	// Copy logonSID so it stays valid after groups buffer is GC'd.
	logonCopy, err := logonSID.Copy()
	if err != nil {
		restrictedTok.Close()
		return 0, nil, err
	}

	// Because CurrentUserSID is disabled, add LogonSID to the restricted token's DefaultDACL
	// so the child process can access kernel objects it creates during DLL initialization
	// (otherwise kernel32/user32 fails with STATUS_DLL_INIT_FAILED 0xC0000142).
	ea := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.NO_INHERITANCE,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_UNKNOWN,
				TrusteeValue: windows.TrusteeValueFromSID(logonCopy),
			},
		},
	}
	var newDefaultDACL *windows.ACL
	r2, _, _ := procSetEntriesInAclW.Call(
		uintptr(len(ea)),
		uintptr(unsafe.Pointer(&ea[0])),
		0,
		uintptr(unsafe.Pointer(&newDefaultDACL)),
	)
	if r2 == 0 && newDefaultDACL != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(newDefaultDACL)))
		td := struct{ DefaultDacl *windows.ACL }{DefaultDacl: newDefaultDACL}
		_ = windows.SetTokenInformation(
			restrictedTok,
			windows.TokenDefaultDacl,
			(*byte)(unsafe.Pointer(&td)),
			uint32(unsafe.Sizeof(td)),
		)
	}

	return restrictedTok, logonCopy, nil
}

func runInRestrictedToken(ctx context.Context, absWorkDir, pyPath, pyDir, code string) (string, error) {
	restrictedTokenMu.Lock()
	defer restrictedTokenMu.Unlock()

	tok, logonSID, err := buildLowILRestrictedToken()
	if err != nil {
		return "", fmt.Errorf("failed to build restricted sandbox token: %w", err)
	}
	defer tok.Close()

	// Grant ephemeral read/write ONLY on absWorkDir for the lifetime of this execution.
	const workDirAccess = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.FILE_GENERIC_EXECUTE | windows.DELETE
	if err := grantDirectoryACL(absWorkDir, logonSID, workDirAccess); err != nil {
		return "", fmt.Errorf("failed to configure workspace sandbox ACL: %w", err)
	}
	defer func() {
		_ = revokeDirectoryACL(absWorkDir, logonSID)
	}()
	_ = setLowIntegrityLabel(absWorkDir)

	readFile, writePipe, nulHandle, err := createSandboxedStdHandles()
	if err != nil {
		return "", err
	}
	defer readFile.Close()
	defer windows.CloseHandle(nulHandle)

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		windows.CloseHandle(writePipe)
		return "", fmt.Errorf("NewProcThreadAttributeList: %w", err)
	}
	defer attrList.Delete()

	inheritHandles := []windows.Handle{writePipe, nulHandle}
	if err := attrList.Update(
		procThreadAttributeHandleList,
		unsafe.Pointer(&inheritHandles[0]),
		uintptr(len(inheritHandles))*unsafe.Sizeof(inheritHandles[0]),
	); err != nil {
		windows.CloseHandle(writePipe)
		return "", fmt.Errorf("Update HANDLE_LIST: %w", err)
	}

	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	si.StdInput = nulHandle
	si.StdOutput = writePipe
	si.StdErr = writePipe
	si.ProcThreadAttributeList = attrList.List()

	cmdLinePtr, err := windows.UTF16PtrFromString(syscall.EscapeArg(pyPath) + " -I -c " + syscall.EscapeArg(code))
	if err != nil {
		windows.CloseHandle(writePipe)
		return "", err
	}
	workDirPtr, err := windows.UTF16PtrFromString(absWorkDir)
	if err != nil {
		windows.CloseHandle(writePipe)
		return "", err
	}
	envBlock := buildSandboxEnv(pyDir, absWorkDir)

	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	err = windows.CreateProcessAsUser(
		tok,
		nil,
		cmdLinePtr,
		nil,
		nil,
		true,
		flags,
		envBlock,
		workDirPtr,
		&si.StartupInfo,
		&pi,
	)
	runtime.KeepAlive(inheritHandles)
	windows.CloseHandle(writePipe)
	if err != nil {
		return "", fmt.Errorf("sandboxed CreateProcessAsUser failed: %w", err)
	}
	return finishSandboxedProcess(ctx, pi, readFile)
}

func createSandboxedStdHandles() (*os.File, windows.Handle, windows.Handle, error) {
	saInherit := windows.SecurityAttributes{
		Length:        uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		InheritHandle: 1,
	}
	var readPipe, writePipe windows.Handle
	if err := windows.CreatePipe(&readPipe, &writePipe, &saInherit, 0); err != nil {
		return nil, 0, 0, fmt.Errorf("CreatePipe: %w", err)
	}
	_ = windows.SetHandleInformation(readPipe, windows.HANDLE_FLAG_INHERIT, 0)
	readFile := os.NewFile(uintptr(readPipe), "python-sandbox-pipe")

	nulPath, _ := windows.UTF16PtrFromString("NUL")
	nulHandle, err := windows.CreateFile(
		nulPath,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		&saInherit,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		readFile.Close()
		windows.CloseHandle(writePipe)
		return nil, 0, 0, fmt.Errorf("open NUL: %w", err)
	}
	return readFile, writePipe, nulHandle, nil
}

func finishSandboxedProcess(ctx context.Context, pi windows.ProcessInformation, readFile *os.File) (string, error) {
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)

	// Attach to a Job Object with KILL_ON_JOB_CLOSE so timeouts kill all descendants cleanly.
	job, jobErr := windows.CreateJobObject(nil, nil)
	if jobErr == nil {
		defer windows.CloseHandle(job)
		var limitInfo windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		limitInfo.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		_, _ = windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limitInfo)),
			uint32(unsafe.Sizeof(limitInfo)),
		)
		_ = windows.AssignProcessToJobObject(job, pi.Process)
	}

	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		return "", fmt.Errorf("ResumeThread: %w", err)
	}

	readCh := make(chan []byte, 1)
	go func() {
		var out bytes.Buffer
		_, _ = io.Copy(&out, io.LimitReader(readFile, maxPythonOutputBytes))
		readCh <- out.Bytes()
	}()

	waitCh := make(chan error, 1)
	go func() {
		_, wErr := windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		waitCh <- wErr
	}()

	var timedOut bool
	select {
	case <-ctx.Done():
		timedOut = true
		_ = windows.TerminateProcess(pi.Process, 1)
		<-waitCh
	case <-waitCh:
	}

	output := string(<-readCh)
	if timedOut {
		return output, fmt.Errorf("python timed out: %w\n%s", ctx.Err(), output)
	}

	var exitCode uint32
	if err := windows.GetExitCodeProcess(pi.Process, &exitCode); err != nil {
		return output, fmt.Errorf("GetExitCodeProcess: %w", err)
	}
	if exitCode != 0 {
		return output, fmt.Errorf("python exited with status %d\n%s", exitCode, output)
	}
	return output, nil
}

func isSameOrAncestor(candidate, target string) bool {
	c := strings.ToLower(filepath.Clean(candidate))
	t := strings.ToLower(filepath.Clean(target))
	if c == t {
		return true
	}
	rel, err := filepath.Rel(c, t)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel))
}
