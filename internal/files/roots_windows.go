package files

import "golang.org/x/sys/windows"

func roots() (r []string) {
	m, _ := windows.GetLogicalDrives()
	for i := range 26 {
		if m>>i&1 != 0 {
			r = append(r, string(rune('A'+i))+`:\`)
		}
	}
	return
}
