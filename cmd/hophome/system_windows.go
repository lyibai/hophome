package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/lyibai/hophome/internal/desk"
	"github.com/lyibai/hophome/internal/helper"
	"github.com/lyibai/hophome/internal/host"
	"github.com/lyibai/hophome/internal/say"
	"github.com/lyibai/hophome/internal/shell"
)

/* 可选的系统服务：只有它才能在锁屏、登录界面和管理员确认窗口上操作。
   服务能替人点「是」，所以谁能连上它必须由管理员决定：密钥和配对记录放在只有管理员能读写的地方，
   配对、改权限都要用管理员身份。否则电脑上的普通程序给自己配一台设备，就拿到管理员权限了。
   画面由一个系统身份的帮手去取，文件和终端由登录用户身份的帮手去做，见 internal/helper。 */

const (
	svcName   = "HopHome"
	uninstKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\HopHome`
	sealed    = "O:BAG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)" // 只有系统和管理员
)

func systemHome() string {
	d, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0) // 不看环境变量：普通程序能改它
	if err != nil {
		d = `C:\Program Files`
	}
	return filepath.Join(d, "HopHome")
}

// systemDir 装成系统服务时，配置在哪里；没有装就是空的
func systemDir() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+svcName, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	k.Close()
	return filepath.Join(systemHome(), "data")
}

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

var errAdmin = errors.New("HopHome 装成了系统服务。请右键「终端」或「命令提示符」，选「以管理员身份运行」，再运行这条命令")

// needAdmin 装成系统服务以后，查看和修改配置都要管理员身份
func needAdmin() error {
	if systemDir() != "" && !elevated() {
		return errAdmin
	}
	return nil
}

func connectSCM() (*mgr.Mgr, error) {
	if !elevated() {
		return nil, errors.New("请右键「终端」或「命令提示符」，选「以管理员身份运行」，再运行一次")
	}
	return mgr.Connect()
}

// installSystem st 是普通方式用的配置，第一次装时搬过去；from 另外指定搬哪一份
func installSystem(ctx context.Context, st *host.Store, from string) error {
	m, err := connectSCM()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	home := systemHome()
	data, exe := filepath.Join(home, "data"), filepath.Join(home, "hophome.exe")
	if from == "" {
		from = st.Dir
	}
	fresh := true
	if _, err := os.Stat(filepath.Join(data, "hophome.json")); err == nil {
		fresh = false
	}
	if fresh {
		if _, err := (&host.Store{Dir: from}).Load(); err != nil {
			return errors.New("还没有设置，请先运行：hophome setup")
		}
	}
	if err := dropService(m); err != nil {
		return err
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	if err := seal(data); err != nil {
		return err
	}
	if err := copySelf(exe); err != nil {
		return err
	}
	if err := uninstall(&host.Store{Dir: from}); err != nil { // 普通方式装的那份停掉，不能两份同时挂号
		return err
	}
	if fresh {
		for _, n := range []string{"hophome.json", "connections.log"} {
			b, err := os.ReadFile(filepath.Join(from, n))
			if err != nil {
				if n == "hophome.json" {
					return err
				}
				continue
			}
			if err = os.WriteFile(filepath.Join(data, n), b, 0o600); err != nil {
				return err
			}
			os.Remove(filepath.Join(from, n)) // 旧的那份普通程序也能读，不留
		}
	}
	s, err := m.CreateService(svcName, exe, mgr.Config{DisplayName: "HopHome", Description: say.T("从别处远程这台电脑"), StartType: mgr.StartAutomatic}, "service")
	if err != nil {
		return err
	}
	defer s.Close()
	s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}, {Type: mgr.ServiceRestart, Delay: 15 * time.Second}, {Type: mgr.ServiceRestart, Delay: time.Minute}}, 86400)
	if k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, uninstKey, registry.SET_VALUE); err == nil { // 能在「设置 → 应用」里卸载
		k.SetStringValue("DisplayName", "HopHome")
		k.SetStringValue("DisplayVersion", Version)
		k.SetStringValue("Publisher", "HopHome")
		k.SetStringValue("DisplayIcon", exe)
		k.SetStringValue("UninstallString", `"`+exe+`" uninstall`)
		k.SetDWordValue("NoModify", 1)
		k.SetDWordValue("NoRepair", 1)
		k.Close()
	}
	return s.Start()
}

// seal 把目录的主人和权限改成只有系统和管理员，里面已有的一起改
func seal(dir string) error {
	sd, err := windows.SecurityDescriptorFromString(sealed)
	if err != nil {
		return err
	}
	o, _, err := sd.Owner()
	if err != nil {
		return err
	}
	a, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, o, nil, a, nil)
}

func dropService(m *mgr.Mgr) error {
	s, err := m.OpenService(svcName)
	if err != nil {
		return nil
	}
	defer s.Close()
	s.Control(svc.Stop)
	for range 50 {
		if q, err := s.Query(); err != nil || q.State == svc.Stopped {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err = s.Delete(); err != nil {
		return err
	}
	time.Sleep(500 * time.Millisecond)
	return nil
}

func uninstallSystem(purge bool) error {
	m, err := connectSCM()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if err := dropService(m); err != nil {
		return err
	}
	registry.DeleteKey(registry.LOCAL_MACHINE, uninstKey)
	home := systemHome()
	if purge {
		if err := os.RemoveAll(filepath.Join(home, "data")); err != nil {
			return err
		}
	}
	exe := filepath.Join(home, "hophome.exe")
	os.Remove(exe + ".old")
	if me, _ := os.Executable(); strings.EqualFold(me, exe) {
		return os.Rename(exe, exe+".old")
	}
	if err := os.Remove(exe); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	os.Remove(home) // 空了才删得掉
	return nil
}

/* ---- 服务 ---- */

type service struct{ job windows.Handle }

func runService() error {
	if ok, _ := svc.IsWindowsService(); !ok {
		return errors.New("只能由 Windows 启动")
	}
	job, err := windows.CreateJobObject(nil, nil) // 服务没了，帮手也跟着没
	if err != nil {
		return err
	}
	li := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	li.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&li)), uint32(unsafe.Sizeof(li)))
	return svc.Run(svcName, &service{job})
}

func (v *service) Execute(_ []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	s <- svc.Status{State: svc.StartPending}
	st := &host.Store{Dir: systemDir(), Sealed: true}
	background(st)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() {
		free, err := single(st)
		if err != nil {
			done <- err
			return
		}
		defer free()
		h := host.New(st)
		h.Desktop = func(c context.Context, n desk.Conn, o desk.Opts) {
			at := uint32(0)
			if o.SAS = !o.ViewOnly && pSAS.Find() == nil; o.SAS {
				n = sasConn{n}
			}
			v.do(c, n, helper.Job{What: "desktop", Desk: o}, func() (*helper.Proc, error) { at = activeSession(); return v.spawn(at, true) }, func() bool { return activeSession() != at })
		}
		as := func(what string) func(context.Context, desk.Conn) {
			return func(c context.Context, n desk.Conn) {
				v.do(c, n, helper.Job{What: what}, func() (*helper.Proc, error) { return v.spawn(activeSession(), false) }, func() bool { return false })
			}
		}
		h.Files = as("files")
		run := as("shell")
		h.Shell.Open = shell.Far(func(c context.Context, n shell.Conn) { run(c, n) })
		h.CanLock = func() bool { return true }
		h.Lock = func() error {
			p, err := v.spawn(activeSession(), false)
			if err != nil { // 没有人登录，本来就锁着
				return nil
			}
			return helper.Tell(p, helper.Job{What: "lock"})
		}
		h.Notify = func(title, msg string, urgent bool) {
			if urgent {
				desk.Notify(title, msg, true)
			} else if p, err := v.spawn(activeSession(), false); err == nil { // 没有人登录就不用提示了，连接记录里有
				helper.Tell(p, helper.Job{What: "notify", Text: msg})
			}
		}
		done <- h.Run(ctx)
	}()
	s <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				s <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				s <- svc.Status{State: svc.StopPending}
				stop()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
				}
				return false, 0
			}
		case err := <-done:
			log.Print(say.Err(err))
			return false, 1 // 按恢复设置再启动
		}
	}
}

func (v *service) do(ctx context.Context, s desk.Conn, j helper.Job, start func() (*helper.Proc, error), stale func() bool) {
	if err := helper.Run(ctx, s, j, start, stale); err != nil {
		log.Print(say.Err(err))
	}
}

// activeSession 有人在用的会话（包括远程桌面连进来的），没有就是登录界面所在的那个
func activeSession() uint32 {
	con := windows.WTSGetActiveConsoleSessionId()
	var p *windows.WTS_SESSION_INFO
	var n uint32
	if windows.WTSEnumerateSessions(0, 0, 1, &p, &n) != nil {
		return con
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(p)))
	best := con
	for _, s := range unsafe.Slice(p, n) {
		if s.State != windows.WTSActive || s.SessionID == 0 {
			continue
		}
		if best = s.SessionID; best == con {
			break
		}
	}
	return best
}

var errNobody = errors.New("现在没有人登录这台电脑。请先在远程桌面里登录，再用文件和终端")

// token 帮手用谁的身份：system 时是系统，否则是那个会话里登录的人
func token(sess uint32, system bool) (t windows.Token, err error) {
	if !system {
		if windows.WTSQueryUserToken(sess, &t) != nil {
			return 0, errNobody
		}
		return t, nil
	}
	var me windows.Token
	if err = windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ALL_ACCESS, &me); err != nil {
		return 0, err
	}
	defer me.Close()
	if err = windows.DuplicateTokenEx(me, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &t); err != nil {
		return 0, err
	}
	if err = windows.SetTokenInformation(t, windows.TokenSessionId, (*byte)(unsafe.Pointer(&sess)), 4); err != nil {
		t.Close()
		return 0, err
	}
	return t, nil
}

// spawn 在那个会话里启动帮手。只把两头管道传给它，别的都不继承
func (v *service) spawn(sess uint32, system bool) (*helper.Proc, error) {
	tk, err := token(sess, system)
	if err != nil {
		return nil, err
	}
	defer tk.Close()
	var ir, iw, or, ow windows.Handle
	if err = windows.CreatePipe(&ir, &iw, nil, 1<<16); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(ir)
	in := os.NewFile(uintptr(iw), "in")
	if err = windows.CreatePipe(&or, &ow, nil, 1<<20); err != nil {
		in.Close()
		return nil, err
	}
	defer windows.CloseHandle(ow)
	out := os.NewFile(uintptr(or), "out")
	fail := func(err error) (*helper.Proc, error) { in.Close(); out.Close(); return nil, err }
	hs := []windows.Handle{ir, ow}
	for _, h := range hs {
		if err = windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return fail(err)
		}
	}
	al, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fail(err)
	}
	defer al.Delete()
	if err = al.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&hs[0]), uintptr(len(hs))*unsafe.Sizeof(hs[0])); err != nil {
		return fail(err)
	}
	var eb *uint16
	if err = windows.CreateEnvironmentBlock(&eb, tk, false); err != nil {
		return fail(err)
	}
	defer windows.DestroyEnvironmentBlock(eb)
	exe, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	dir := filepath.Dir(exe)
	if !system {
		if d, err := tk.GetUserProfileDirectory(); err == nil {
			dir = d
		}
	}
	cl, _ := windows.UTF16PtrFromString(syscall.EscapeArg(exe) + " helper")
	app, _ := windows.UTF16PtrFromString(exe)
	wd, _ := windows.UTF16PtrFromString(dir)
	dt, _ := windows.UTF16PtrFromString(`winsta0\default`)
	si := windows.StartupInfoEx{ProcThreadAttributeList: al.List()}
	si.Cb, si.Desktop, si.Flags, si.StdInput, si.StdOutput = uint32(unsafe.Sizeof(si)), dt, windows.STARTF_USESTDHANDLES, ir, ow
	var pi windows.ProcessInformation
	if err = windows.CreateProcessAsUser(tk, app, cl, nil, nil, true, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW|windows.CREATE_SUSPENDED, eb, wd, &si.StartupInfo, &pi); err != nil {
		return fail(fmt.Errorf("CreateProcessAsUser: %w", err))
	}
	windows.AssignProcessToJobObject(v.job, pi.Process)
	windows.ResumeThread(pi.Thread)
	windows.CloseHandle(pi.Thread)
	return &helper.Proc{In: in, Out: out, Kill: func() {
		if e, _ := windows.WaitForSingleObject(pi.Process, 1000); e != windows.WAIT_OBJECT_0 {
			windows.TerminateProcess(pi.Process, 1)
		}
		windows.CloseHandle(pi.Process)
	}}, nil
}

/* ---- Ctrl+Alt+Del ----
   有的锁屏必须先按它才能输入密码。Windows 只听系统服务的，还要策略允许；策略没开时，只在按的那一下打开 */

var (
	pSAS  = windows.NewLazySystemDLL("sas.dll").NewProc("SendSAS")
	sasMu sync.Mutex
)

// sasConn 截下对方说的「按 Ctrl+Alt+Del」，由服务自己来按
type sasConn struct{ desk.Conn }

func (c sasConn) Recv(ctx context.Context) ([]byte, error) {
	for {
		b, err := c.Conn.Recv(ctx)
		if err != nil || !helper.IsSAS(b) {
			return b, err
		}
		if sasMu.TryLock() { // 连着按只算一次
			go func() { defer sasMu.Unlock(); sendSAS() }()
		}
	}
}

func (c sasConn) RTT() time.Duration {
	if l, ok := c.Conn.(desk.Line); ok {
		return l.RTT()
	}
	return 0
}

func sendSAS() {
	const name = "SoftwareSASGeneration" // 1 只许服务，2 只许辅助工具，3 都许
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		log.Print(err)
		return
	}
	defer k.Close()
	old, _, err := k.GetIntegerValue(name)
	if old&1 == 0 {
		if e := k.SetDWordValue(name, uint32(old)|1); e != nil {
			log.Print(e)
			return
		}
		defer func() {
			if err != nil {
				k.DeleteValue(name)
			} else {
				k.SetDWordValue(name, uint32(old))
			}
		}()
	}
	pSAS.Call(0)
	time.Sleep(time.Second) // 等系统读完策略再改回去
}

func runHelper(ctx context.Context) error {
	in, out := io.Reader(os.Stdin), io.Writer(os.Stdout)
	log.SetOutput(io.Discard)
	os.Stdout = os.Stderr // 别的地方不小心打印的东西不能混进管道
	return helper.Serve(ctx, in, out)
}
