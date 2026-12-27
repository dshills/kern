package interp

import "syscall"

// statMtime is the modification time of a stat result.
func statMtime(st *syscall.Stat_t) (sec, nsec int64) { return st.Mtim.Sec, st.Mtim.Nsec }

// statMode is the file mode bits of a stat result.
func statMode(st *syscall.Stat_t) uint32 { return st.Mode }
