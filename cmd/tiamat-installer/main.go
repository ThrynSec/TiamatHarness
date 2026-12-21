//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed payload.zip
var payloadZip []byte

//go:embed logo.png
var logoPNG []byte

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	dwmapi               = windows.NewLazySystemDLL("dwmapi.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procLoadImageW       = user32.NewProc("LoadImageW")
	procSendMsgW         = user32.NewProc("SendMessageW")
	procPostMsgW         = user32.NewProc("PostMessageW")
	procGetWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW  = user32.NewProc("CallWindowProcW")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procReleaseCapture   = user32.NewProc("ReleaseCapture")
	procDwmSetWinAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrame   = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procGetModH          = kernel32.NewProc("GetModuleHandleW")
)

const (
	appVersion    = "0.8.2"
	uninstallKey  = `Software\Microsoft\Windows\CurrentVersion\Uninstall\TiamatHarness`
	imageIcon     = 1
	lrDefault     = 0x00000040
	wmSetIcon     = 0x0080
	wmClose       = 0x0010
	wmNCCalcSize  = 0x0083
	wmNCLBtnDown  = 0x00A1
	htCaption     = 2
	iconSmall     = 0
	iconBig       = 1
	iconResID     = 1
	gwlStyle      = ^uintptr(15)
	gwlpWndProc   = ^uintptr(3)
	wsCaption     = 0x00C00000
	wsThickFrame  = 0x00040000
	swpNoMove     = 0x0002
	swpNoSize     = 0x0001
	swpNoZOrder   = 0x0004
	swpFrameChg   = 0x0020
	dwmwaCorner   = 33
	dwmwcpRound   = 2
)

type margins struct{ Left, Right, Top, Bottom int32 }

var origWndProc uintptr

func customWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == wmNCCalcSize && wParam != 0 {
		return 0
	}
	ret, _, _ := procCallWindowProcW.Call(origWndProc, hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func applyFramelessAndIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	hInst, _, _ := procGetModH.Call(0)
	hIconBig, _, _ := procLoadImageW.Call(hInst, uintptr(iconResID), imageIcon, 32, 32, lrDefault)
	hIconSmall, _, _ := procLoadImageW.Call(hInst, uintptr(iconResID), imageIcon, 16, 16, lrDefault)
	if hIconBig != 0 {
		procSendMsgW.Call(hwnd, wmSetIcon, iconBig, hIconBig)
	}
	if hIconSmall != 0 {
		procSendMsgW.Call(hwnd, wmSetIcon, iconSmall, hIconSmall)
	}

	cb := syscall.NewCallback(customWndProc)
	origWndProc, _, _ = procSetWindowLongPtr.Call(hwnd, gwlpWndProc, cb)

	style, _, _ := procGetWindowLongPtr.Call(hwnd, gwlStyle)
	style &^= wsCaption | wsThickFrame
	procSetWindowLongPtr.Call(hwnd, gwlStyle, style)

	m := margins{Bottom: 1}
	procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&m)))
	pref := uint32(dwmwcpRound)
	procDwmSetWinAttr.Call(hwnd, dwmwaCorner, uintptr(unsafe.Pointer(&pref)), unsafe.Sizeof(pref))
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpFrameChg)
}

func defaultInstallDir() string {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		home, _ := os.UserHomeDir()
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(localAppData, "Programs", "TiamatHarness")
}

type InstallOptions struct {
	InstallDir      string `json:"install_dir"`
	DesktopShortcut bool   `json:"desktop_shortcut"`
	StartMenu       bool   `json:"start_menu"`
	AddToPath       bool   `json:"add_to_path"`
}

type InstallResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	ExePath string `json:"exe_path,omitempty"`
}

func performInstall(opts InstallOptions) InstallResult {
	dir := strings.TrimSpace(opts.InstallDir)
	if dir == "" {
		dir = defaultInstallDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return InstallResult{OK: false, Message: fmt.Sprintf("Failed to create folder %s: %v", dir, err)}
	}

	// 1. Extract embedded payload.zip
	zr, err := zip.NewReader(bytes.NewReader(payloadZip), int64(len(payloadZip)))
	if err != nil {
		return InstallResult{OK: false, Message: fmt.Sprintf("Corrupt installer payload: %v", err)}
	}
	for _, f := range zr.File {
		target := filepath.Join(dir, filepath.Base(f.Name))
		rc, err := f.Open()
		if err != nil {
			return InstallResult{OK: false, Message: fmt.Sprintf("Extract %s: %v", f.Name, err)}
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			rc.Close()
			return InstallResult{OK: false, Message: fmt.Sprintf("Write %s (close Tiamat if running): %v", target, err)}
		}
		_, copyErr := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if copyErr != nil {
			return InstallResult{OK: false, Message: fmt.Sprintf("Copy %s: %v", f.Name, copyErr)}
		}
	}

	// 2. Copy self as uninstall.exe for Windows Add/Remove Programs
	selfExe, err := os.Executable()
	uninstallExe := filepath.Join(dir, "uninstall.exe")
	if err == nil && !strings.EqualFold(selfExe, uninstallExe) {
		if data, rErr := os.ReadFile(selfExe); rErr == nil {
			_ = os.WriteFile(uninstallExe, data, 0o755)
		}
	}

	tiamatExe := filepath.Join(dir, "tiamat.exe")
	consoleExe := filepath.Join(dir, "tiamat_console.exe")
	icoPath := filepath.Join(dir, "TiamatHarness.ico")

	// 3. Create Windows Shortcuts (.lnk)
	if opts.DesktopShortcut {
		desktop := filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
		_ = createShortcut(filepath.Join(desktop, "Tiamat Harness.lnk"), tiamatExe, "", dir, icoPath, "Tiamat Harness — Multi-Agent AI Runtime")
	}
	if opts.StartMenu {
		startDir := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Tiamat Harness")
		_ = os.MkdirAll(startDir, 0o755)
		_ = createShortcut(filepath.Join(startDir, "Tiamat Harness.lnk"), tiamatExe, "", dir, icoPath, "Launch Tiamat Harness")
		_ = createShortcut(filepath.Join(startDir, "Tiamat Harness (Console).lnk"), consoleExe, "", dir, icoPath, "Launch Tiamat Harness in Console Mode")
		_ = createShortcut(filepath.Join(startDir, "Uninstall Tiamat Harness.lnk"), uninstallExe, "--uninstall", dir, icoPath, "Uninstall Tiamat Harness")
	}

	// 4. Add install dir to User PATH if requested
	if opts.AddToPath {
		_ = addToUserPath(dir)
	}

	// 5. Register in Windows Add/Remove Programs (HKCU)
	_ = registerUninstaller(dir, icoPath, uninstallExe)

	return InstallResult{
		OK:      true,
		Message: fmt.Sprintf("Tiamat Harness %s installed to %s", appVersion, dir),
		ExePath: tiamatExe,
	}
}

func performUninstall(installDir string) InstallResult {
	if installDir == "" {
		if k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE); err == nil {
			if loc, _, err := k.GetStringValue("InstallLocation"); err == nil && loc != "" {
				installDir = loc
			}
			k.Close()
		}
	}
	if installDir == "" {
		installDir = defaultInstallDir()
	}

	// V-04: Validate target installDir and pass via env var (zero shell interpolation / command injection).
	cleanDir := filepath.Clean(installDir)
	if !filepath.IsAbs(cleanDir) || len(cleanDir) <= 3 {
		return InstallResult{OK: false, Message: "Refusing to remove invalid install directory."}
	}
	if _, err := os.Stat(filepath.Join(cleanDir, "tiamat.exe")); err != nil {
		return InstallResult{OK: false, Message: "Target directory does not appear to contain Tiamat Harness."}
	}

	// Remove Desktop & Start Menu shortcuts
	_ = os.Remove(filepath.Join(os.Getenv("USERPROFILE"), "Desktop", "Tiamat Harness.lnk"))
	_ = os.RemoveAll(filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Tiamat Harness"))

	// Remove from User PATH & Uninstall Registry
	_ = removeFromUserPath(cleanDir)
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallKey)

	// Schedule removal of install directory via PowerShell -LiteralPath using env var (keeps ~/.tiamat safe).
	ps := `Start-Sleep -Seconds 2; Remove-Item -LiteralPath $env:TIAMAT_UNINSTALL_DIR -Recurse -Force -ErrorAction SilentlyContinue`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.Env = append(os.Environ(), "TIAMAT_UNINSTALL_DIR="+cleanDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()

	return InstallResult{
		OK:      true,
		Message: "Tiamat Harness has been uninstalled. Your bots and settings in ~/.tiamat were preserved.",
	}
}

func createShortcut(lnkPath, targetPath, args, workDir, iconPath, desc string) error {
	esc := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
	ps := fmt.Sprintf(
		`$s=(New-Object -ComObject WScript.Shell).CreateShortcut('%s');`+
			`$s.TargetPath='%s';$s.Arguments='%s';$s.WorkingDirectory='%s';`+
			`$s.IconLocation='%s';$s.Description='%s';$s.Save()`,
		esc(lnkPath), esc(targetPath), esc(args), esc(workDir), esc(iconPath), esc(desc),
	)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

func registerUninstaller(installDir, iconPath, uninstallExe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	_ = k.SetStringValue("DisplayName", "Tiamat Harness")
	_ = k.SetStringValue("DisplayVersion", appVersion)
	_ = k.SetStringValue("Publisher", "Tiamat Harness")
	_ = k.SetStringValue("InstallLocation", installDir)
	_ = k.SetStringValue("DisplayIcon", iconPath)
	_ = k.SetStringValue("UninstallString", fmt.Sprintf(`"%s" --uninstall`, uninstallExe))
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	return nil
}

func addToUserPath(dir string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	cur, _, _ := k.GetStringValue("Path")
	for _, part := range strings.Split(cur, ";") {
		if strings.EqualFold(strings.TrimSpace(part), dir) {
			return nil
		}
	}
	next := dir
	if strings.TrimSpace(cur) != "" {
		next = strings.TrimRight(cur, ";") + ";" + dir
	}
	return k.SetExpandStringValue("Path", next)
}

func removeFromUserPath(dir string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	cur, _, err := k.GetStringValue("Path")
	if err != nil {
		return nil
	}
	var kept []string
	for _, part := range strings.Split(cur, ";") {
		p := strings.TrimSpace(part)
		if p != "" && !strings.EqualFold(p, dir) {
			kept = append(kept, p)
		}
	}
	return k.SetExpandStringValue("Path", strings.Join(kept, ";"))
}

func pickInstallFolder(currentDir string) string {
	initDir := strings.TrimSpace(currentDir)
	if initDir != "" {
		if st, err := os.Stat(initDir); err != nil || !st.IsDir() {
			parent := filepath.Dir(initDir)
			if st2, err2 := os.Stat(parent); err2 == nil && st2.IsDir() {
				initDir = parent
			} else {
				initDir = ""
			}
		}
	}
	ps := strings.Join([]string{
		`Add-Type -AssemblyName System.Windows.Forms`,
		`$owner = New-Object System.Windows.Forms.Form`,
		`$owner.TopMost = $true`,
		`$owner.ShowInTaskbar = $false`,
		`$owner.WindowState = [System.Windows.Forms.FormWindowState]::Minimized`,
		`$f = New-Object System.Windows.Forms.FolderBrowserDialog`,
		`$f.Description = 'Choose Tiamat Harness Installation Folder'`,
		`$f.ShowNewFolderButton = $true`,
		`if ($env:TIAMAT_BROWSE_INIT -and (Test-Path -LiteralPath $env:TIAMAT_BROWSE_INIT)) { $f.SelectedPath = $env:TIAMAT_BROWSE_INIT }`,
		`try {`,
		`  if ($f.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Out.Write($f.SelectedPath) }`,
		`} finally {`,
		`  $f.Dispose()`,
		`  $owner.Dispose()`,
		`}`,
	}, "; ")
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if initDir != "" {
		cmd.Env = append(os.Environ(), "TIAMAT_BROWSE_INIT="+initDir)
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func buildInstallerHTML(isUninstall bool, defDir string) string {
	mode := "install"
	if isUninstall {
		mode = "uninstall"
	}
	escapedDir := html.EscapeString(defDir)
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<title>Tiamat Harness Setup</title>
<style>
  * { box-sizing: border-box; margin: 0; padding: 0; font-family: "Segoe UI", -apple-system, sans-serif; }
  html, body { height: 100%%; background: #141416; color: #EDEDEA; overflow: hidden; user-select: none; }
  .shell { display: flex; flex-direction: column; height: 100%%; border: 1px solid #2A2A2E; }
  .titlebar {
    height: 36px; display: flex; align-items: center; justify-content: space-between;
    padding: 0 12px; background: #1C1C1F; border-bottom: 1px solid #2A2A2E;
  }
  .brand { display: flex; align-items: center; gap: 8px; font-size: 13px; font-weight: 600; pointer-events: none; }
  .brand img { width: 18px; height: 18px; object-fit: contain; }
  .close-btn {
    width: 28px; height: 28px; border: none; background: transparent; color: #98968E;
    border-radius: 6px; cursor: pointer; font-size: 16px; display: flex; align-items: center; justify-content: center;
  }
  .close-btn:hover { background: #E11D48; color: white; }
  .body { flex: 1; padding: 28px 32px; display: flex; flex-direction: column; justify-content: space-between; }
  .hero { display: flex; align-items: center; gap: 18px; margin-bottom: 20px; }
  .hero img { width: 64px; height: 64px; object-fit: contain; }
  .hero h1 { font-size: 24px; font-weight: 600; letter-spacing: -0.02em; }
  .hero p { font-size: 12.5px; color: #98968E; margin-top: 4px; line-height: 1.45; }
  .card { background: #1C1C1F; border: 1px solid #2A2A2E; border-radius: 14px; padding: 16px; }
  label.field-label { display: block; font-size: 11.5px; color: #98968E; margin-bottom: 6px; font-weight: 500; }
  .dir-row { display: flex; align-items: center; gap: 8px; }
  input[type=text] {
    flex: 1; min-width: 0; background: #141416; border: 1px solid #2A2A2E; border-radius: 10px;
    padding: 9px 12px; color: #EDEDEA; font-family: Consolas, monospace; font-size: 12px; outline: none;
  }
  input[type=text]:focus { border-color: #B85D5D; }
  .btn-browse {
    flex-shrink: 0; border-radius: 10px; padding: 9px 13px; font-size: 12px; font-weight: 600;
    background: #232327; color: #EDEDEA; border: 1px solid #2A2A2E; cursor: pointer;
    transition: border-color 0.15s, background 0.15s;
  }
  .btn-browse:hover:not(:disabled) { border-color: #4A4A52; background: #2A2A30; }
  .btn-browse:disabled { opacity: 0.45; cursor: not-allowed; }
  .checks { display: flex; flex-direction: column; gap: 10px; margin-top: 14px; }
  .check { display: flex; align-items: center; gap: 9px; font-size: 12.5px; color: #D4D3CE; cursor: pointer; }
  .check input { accent-color: #C94A38; width: 15px; height: 15px; cursor: pointer; }
  .status {
    margin-top: 14px; padding: 10px 12px; border-radius: 10px; font-size: 12px; display: none; line-height: 1.45;
  }
  .status.ok { display: block; background: rgba(16,185,129,0.12); border: 1px solid rgba(16,185,129,0.35); color: #6EE7B7; }
  .status.err { display: block; background: rgba(244,63,94,0.12); border: 1px solid rgba(244,63,94,0.35); color: #FDA4AF; }
  .footer { display: flex; justify-content: flex-end; gap: 10px; margin-top: 20px; }
  .btn {
    border-radius: 10px; padding: 9px 18px; font-size: 12.5px; font-weight: 600; cursor: pointer; border: none; transition: opacity 0.15s;
  }
  .btn:disabled { opacity: 0.45; cursor: not-allowed; }
  .btn-ghost { background: #232327; color: #EDEDEA; border: 1px solid #2A2A2E; }
  .btn-primary { background: linear-gradient(135deg, #D94826, #A81C1C); color: #FFFFFF; }
  .btn-primary:hover:not(:disabled) { opacity: 0.92; }
</style>
</head>
<body>
<div class="shell">
  <div class="titlebar" onmousedown="if(event.button===0 && !event.target.closest('button')) window.setupDrag()">
    <div class="brand">
      <img src="/logo.png" alt="Tiamat" />
      <span>Tiamat Harness Setup v%s</span>
    </div>
    <button class="close-btn" onclick="window.setupClose()">✕</button>
  </div>

  <div class="body">
    <div>
      <div class="hero">
        <img src="/logo.png" alt="Tiamat Logo" />
        <div>
          <h1 id="title">Install Tiamat Harness</h1>
          <p id="subtitle">Local-first, single-binary AI Agent Harness with persistent dragon bots, Teams, Swarms, MCP &amp; Discord.</p>
        </div>
      </div>

      <div class="card" id="install-panel">
        <label class="field-label">Installation Folder</label>
        <div class="dir-row">
          <input id="installDir" type="text" value="%s" />
          <button type="button" class="btn-browse" id="browseBtn" onclick="browseFolder()">Browse…</button>
        </div>
        <div class="checks">
          <label class="check"><input id="desktop" type="checkbox" checked /> Create Desktop shortcut</label>
          <label class="check"><input id="startMenu" type="checkbox" checked /> Create Start Menu shortcuts (Desktop, Console &amp; Uninstall)</label>
          <label class="check"><input id="addPath" type="checkbox" checked /> Add install folder to User PATH</label>
        </div>
      </div>

      <div class="card" id="uninstall-panel" style="display:none;">
        <p style="font-size:13px; line-height:1.55; color:#D4D3CE;">
          This will remove <strong>Tiamat Harness</strong> executables, Desktop/Start Menu shortcuts, and registry entries.<br/><br/>
          Your persistent bots, memory, and SQLite chats in <code style="color:#FDA4AF;">~/.tiamat/</code> will be kept safe.
        </p>
      </div>

      <div id="status" class="status"></div>
    </div>

    <div class="footer" id="footer-actions">
      <button class="btn btn-ghost" onclick="window.setupClose()">Cancel</button>
      <button class="btn btn-primary" id="mainBtn" onclick="runAction()">Install</button>
    </div>
  </div>
</div>

<script>
  const MODE = %q;
  let installedExe = '';

  if (MODE === 'uninstall') {
    document.getElementById('title').textContent = 'Uninstall Tiamat Harness';
    document.getElementById('subtitle').textContent = 'Remove Tiamat Harness from this computer.';
    document.getElementById('install-panel').style.display = 'none';
    document.getElementById('uninstall-panel').style.display = 'block';
    document.getElementById('mainBtn').textContent = 'Uninstall';
  }

  async function browseFolder() {
    const btn = document.getElementById('browseBtn');
    const inp = document.getElementById('installDir');
    btn.disabled = true;
    btn.textContent = 'Opening…';
    try {
      const picked = await window.setupBrowse(inp.value);
      if (picked) {
        inp.value = picked;
      }
    } catch (_) {
      // ignore if canceled
    } finally {
      btn.disabled = false;
      btn.textContent = 'Browse…';
    }
  }

  async function runAction() {
    const btn = document.getElementById('mainBtn');
    const st = document.getElementById('status');
    btn.disabled = true;
    st.className = 'status';
    try {
      if (MODE === 'uninstall') {
        btn.textContent = 'Uninstalling…';
        const res = await window.setupUninstall();
        st.className = 'status ' + (res.ok ? 'ok' : 'err');
        st.textContent = res.message;
        if (res.ok) {
          document.getElementById('footer-actions').innerHTML =
            '<button class="btn btn-primary" onclick="window.setupClose()">Finish</button>';
        } else {
          btn.disabled = false;
          btn.textContent = 'Uninstall';
        }
        return;
      }

      btn.textContent = 'Installing…';
      const res = await window.setupInstall({
        install_dir: document.getElementById('installDir').value,
        desktop_shortcut: document.getElementById('desktop').checked,
        start_menu: document.getElementById('startMenu').checked,
        add_to_path: document.getElementById('addPath').checked,
      });
      st.className = 'status ' + (res.ok ? 'ok' : 'err');
      st.textContent = res.message;
      if (res.ok) {
        installedExe = res.exe_path || '';
        document.getElementById('footer-actions').innerHTML =
          '<button class="btn btn-ghost" onclick="window.setupClose()">Close</button>' +
          '<button class="btn btn-primary" onclick="launchAndClose()">Launch Tiamat Harness</button>';
      } else {
        btn.disabled = false;
        btn.textContent = 'Install';
      }
    } catch (e) {
      st.className = 'status err';
      st.textContent = String(e);
      btn.disabled = false;
      btn.textContent = MODE === 'uninstall' ? 'Uninstall' : 'Install';
    }
  }

  async function launchAndClose() {
    await window.setupLaunch();
    window.setupClose();
  }
</script>
</body>
</html>`, appVersion, escapedDir, mode)
}

func main() {
	uninstallFlag := flag.Bool("uninstall", false, "Run in uninstall mode")
	flag.Parse()

	defDir := defaultInstallDir()
	htmlPage := buildInstallerHTML(*uninstallFlag, defDir)

	// Serve installer HTML & logo over localhost:0 (avoids WebView2's 2MB NavigateToString limit).
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(htmlPage))
	})
	mux.HandleFunc("/logo.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(logoPNG)
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("listen installer ui: %v", err)
	}
	httpSrv := &http.Server{Handler: mux}
	go httpSrv.Serve(ln)
	defer httpSrv.Close()

	dataPath, err := os.MkdirTemp("", "tiamat-setup-*")
	if err != nil {
		log.Fatalf("create installer temp dir: %v", err)
	}
	defer os.RemoveAll(dataPath)

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  dataPath,
		WindowOptions: webview2.WindowOptions{
			Title:  "Tiamat Harness Setup",
			Width:  580,
			Height: 460,
			IconId: iconResID,
			Center: true,
		},
	})
	if w == nil {
		log.Fatal("failed to initialize WebView2 installer window")
	}
	defer w.Destroy()

	hwnd := uintptr(unsafe.Pointer(w.Window()))
	applyFramelessAndIcon(hwnd)

	var lastInstalledExe string

	_ = w.Bind("setupDrag", func() {
		w.Dispatch(func() {
			procReleaseCapture.Call()
			procSendMsgW.Call(hwnd, wmNCLBtnDown, htCaption, 0)
		})
	})
	_ = w.Bind("setupClose", func() {
		w.Dispatch(func() {
			procPostMsgW.Call(hwnd, wmClose, 0, 0)
		})
	})
	_ = w.Bind("setupBrowse", func(currentDir string) string {
		return pickInstallFolder(currentDir)
	})
	_ = w.Bind("setupInstall", func(opts InstallOptions) InstallResult {
		res := performInstall(opts)
		if res.OK && res.ExePath != "" {
			lastInstalledExe = res.ExePath
		}
		return res
	})
	_ = w.Bind("setupUninstall", func() InstallResult {
		return performUninstall("")
	})
	// V-16: Zero-arg setupLaunch launches only the Go-tracked installed executable.
	_ = w.Bind("setupLaunch", func() {
		if lastInstalledExe != "" {
			cmd := exec.Command(lastInstalledExe)
			_ = cmd.Start()
		}
	})

	w.SetSize(580, 460, webview2.HintFixed)
	w.Navigate("http://" + ln.Addr().String() + "/")
	w.Run()
}
