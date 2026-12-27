package host

import (
	"os/exec"
	"os/user"
)

// protect 只留当前用户的权限；Windows 不认 0600
func protect(p string) {
	if u, err := user.Current(); err == nil {
		exec.Command("icacls", p, "/inheritance:r", "/grant:r", "*"+u.Uid+":F").Run()
	}
}
