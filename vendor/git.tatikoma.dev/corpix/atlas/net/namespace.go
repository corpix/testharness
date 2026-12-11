package net

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"time"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sys/unix"

	"git.tatikoma.dev/corpix/atlas/errors"
)

const NamedNsDir = "/run/netns"

// captured at init, before anything can move a thread out of it: an empty
// namespace name means this namespace, not the calling thread's current one.
var rootNs NsHandle

func init() {
	ns, err := GetNs()
	if err != nil {
		panic(errors.Wrap(err, "failed to capture root network namespace"))
	}
	rootNs = ns
}

type (
	NsFd      = netlink.NsFd
	NsPid     = netlink.NsPid
	NsHandle  = netns.NsHandle
	NsHandles []NsHandle

	NsStat struct {
		Dev uint64
		Ino uint64
	}
	NsHandleStat struct {
		NsHandle
		NsStat
	}
)

func (l NsHandles) Close() {
	for _, ns := range l {
		CloseNs(ns)
	}
}

// SwitchNs create namespace and set it to running thread.
func SwitchNs() (NsHandle, error) {
	return netns.New()
}

// CreateNamedNs creates a named namespace, keeping the current thread in its own namespace
func CreateNamedNs(name string) error {
	_, err := CallWithNsGuard(func() (void, error) {
		h, err := netns.NewNamed(name)
		if err != nil {
			if os.IsExist(err) {
				return void{}, nil
			}
			return void{}, errors.Wrapf(err, "failed to create ns %q", name)
		}
		return void{}, h.Close()
	})
	return err
}

// SwitchNamedNs moves the current thread into an existing namespace, failing if it does not exist
func SwitchNamedNs(name string) error {
	h, err := GetNamedNs(name)
	if err != nil {
		return errors.Wrapf(err, "failed to get ns %q", name)
	}
	defer func() { _ = h.Close() }()

	err = SetNs(h)
	if err != nil {
		return errors.Wrapf(err, "failed to set ns %q by handle", name)
	}
	return nil
}

func GetNs() (NsHandle, error) {
	return netns.Get()
}

func SetNsIdByFd(fd NsFd, nsid int) error {
	return netlink.SetNetNsIdByFd(int(fd), nsid)
}

func GetNsIdByFd(fd NsFd) (int, error) {
	return netlink.GetNetNsIdByFd(int(fd))
}

func GetNsStat(ns NsHandle) (NsStat, error) {
	s := unix.Stat_t{}
	err := unix.Fstat(int(ns), &s)
	if err != nil {
		return NsStat{}, err
	}

	return NsStat{
		Dev: s.Dev,
		Ino: s.Ino,
	}, nil
}

func GetNsInoName(dev uint64, ino uint64) (string, error) {
	files, err := os.ReadDir(NamedNsDir)
	if err != nil {
		return "", err
	}

	for _, file := range files {
		if file.IsDir() {
			continue
		}

		filePath := path.Join(NamedNsDir, file.Name())
		var fileStat unix.Stat_t
		if err := unix.Stat(filePath, &fileStat); err != nil {
			continue
		}

		if ino == fileStat.Ino && dev == fileStat.Dev {
			return file.Name(), nil
		}
	}

	return "", nil
}

func GetNsNameStat(name string) (NsStat, error) {
	var stat unix.Stat_t
	err := unix.Stat(path.Join(NamedNsDir, name), &stat)
	if err != nil {
		return NsStat{}, err
	}
	return NsStat{
		Dev: stat.Dev,
		Ino: stat.Ino,
	}, nil
}

func GetNsName(ns NsHandle) (string, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(ns), &stat); err != nil {
		return "", err
	}

	return GetNsInoName(stat.Dev, stat.Ino)
}

func NamedNsPath(name string) string {
	if name == "" {
		return ""
	}
	return filepath.Join(NamedNsDir, name)
}

func GetNamedNs(name string) (NsHandle, error) {
	return netns.GetFromName(name)
}

func GetNamedNsHandles() (NsHandles, error) {
	names, err := GetNamedNsNames()
	if err != nil {
		return nil, err
	}
	nsHandles := make(NsHandles, 0, len(names))
	for _, name := range names {
		ns, err := GetNamedNs(name)
		if err != nil {
			nsHandles.Close()
			return nil, err
		}
		nsHandles = append(nsHandles, ns)
	}
	return nsHandles, nil
}

func GetNamedNsNames() ([]string, error) {
	entries, err := os.ReadDir(NamedNsDir)
	if err != nil {
		return nil, errors.Wrap(err, "failed to read named namespaces dir")
	}

	names := make([]string, len(entries))
	for n, v := range entries {
		names[n] = v.Name()
	}

	return names, nil
}

// GetNsHandles returns a handle for every named namespace and for the root
// namespace. Close leaves the shared root handle open.
func GetNsHandles() (NsHandles, error) {
	named, err := GetNamedNsHandles()
	if err != nil {
		return nil, err
	}

	nsHandles := make(NsHandles, 0, len(named)+1)
	nsHandles = append(nsHandles, named...)
	nsHandles = append(nsHandles, rootNs)

	return nsHandles, nil
}

func SetNs(h NsHandle) error {
	return netns.Set(h)
}

func DeleteNamedNs(name string) error {
	return netns.DeleteNamed(name)
}

func MoveToNamedNs(name string, link Link) error {
	h, err := GetNamedNs(name)
	if err != nil {
		return errors.Wrapf(err, "failed to get named ns %q", name)
	}
	defer func() { _ = h.Close() }()
	return netlink.LinkSetNsFd(link, int(h))
}

func RootNs() NsHandle {
	return rootNs
}

func CloseNs(h NsHandle) {
	if h == rootNs {
		return
	}
	_ = h.Close()
}

func WithNamedNs(name string, fn func() error) error {
	if name == "" {
		return WithNs(rootNs, fn)
	}
	return CallWithSetNs(name, SwitchNamedNs, fn)
}

func WithNs(h NsHandle, fn func() error) error {
	return CallWithSetNs(h, SetNs, fn)
}

//

func CallWithNsGuard[T any](do func() (T, error)) (T, error) {
	var (
		eg errgroup.Group
		h  T
	)

	eg.Go(func() error {
		// retrieve and store the calling os thread's network namespace so the
		// thread can be reassigned to it after creating a socket in another network
		// namespace.
		runtime.LockOSThread()

		ns, err := GetNs()
		if err != nil {
			// no thread-local manipulation, unlock.
			runtime.UnlockOSThread()
			return errors.Wrap(err, "failed to get ns")
		}
		defer func() { _ = ns.Close() }()

		// beyond this point, the thread's network namespace is poisoned. do not
		// unlock the os thread until all network namespace manipulation completes
		// to avoid returning to the caller with altered thread-local state.

		h, err = do()

		if nerr := SetNs(ns); nerr != nil {
			// failed to restore original namespace. stay locked and return an
			// error so the runtime retires the thread instead of reusing it.
			return errors.Wrap(nerr, "failed to restore original ns")
		}

		// no more thread-local state manipulation.
		runtime.UnlockOSThread()
		return err
	})

	return h, eg.Wait()
}

func CallWithSetNs[T any](h T, setNs func(T) error, fn func() error) error {
	_, err := CallWithNsGuard(func() (T, error) {
		err := setNs(h)
		if err != nil {
			return h, errors.Wrap(err, "failed to set ns")
		}

		return h, fn()
	})

	return err
}

//

func CheckNamedNsDir() error {
	info, err := os.Stat(NamedNsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return errors.Errorf("directory %d does not exist", NamedNsDir)
		}
		return errors.Wrapf(err, "failed to stat %q", NamedNsDir)
	}

	if !info.IsDir() {
		return errors.Errorf("not a directory %q", NamedNsDir)
	}

	tempFile := filepath.Join(NamedNsDir, fmt.Sprintf(".test-%d", time.Now().UnixNano()))
	f, err := os.Create(tempFile)
	if err != nil {
		return errors.Wrapf(err, "directory %q is not writable", NamedNsDir)
	}
	_ = f.Close()

	err = os.Remove(tempFile)
	if err != nil {
		return errors.Wrapf(err, "failed to remove temporary file %q", tempFile)
	}

	return nil
}

func WalkNsHandles(nsHandles NsHandles, fn func(ns NsHandle) error) error {
	for _, nsHandle := range nsHandles {
		err := WithNs(nsHandle, func() error {
			err := fn(nsHandle)
			if err == ErrStopIteration {
				return nil
			}
			return err
		})
		if err != nil {
			return errors.Wrapf(err, "failed to process namespace %q", nsHandle.UniqueId())
		}
	}

	return nil
}

func WalkNamedNs(fn func(ns NsHandle) error) error {
	nsHandles, err := GetNamedNsHandles()
	if err != nil {
		return err
	}
	defer nsHandles.Close()
	return WalkNsHandles(nsHandles, fn)
}

func WalkNs(fn func(ns NsHandle) error) error {
	nsHandles, err := GetNsHandles()
	if err != nil {
		return err
	}
	defer nsHandles.Close()
	return WalkNsHandles(nsHandles, fn)
}

// MapNsid maps nsid to handles.
// If no nsid for handle currently available then asks kernel
// to allocate new, if nsid is still -1 then handle is ignored.
func MapNsid(hs NsHandles) (map[int]NsHandle, error) {
	nsMap := map[int]NsHandle{}
	for _, h := range hs {
		id, err := GetNsIdByFd(NsFd(h))
		if err != nil {
			return nil, errors.Wrapf(
				err, "failed to get ns %s id by fd #%d",
				h.String(), NsFd(h),
			)
		}
		if id < 0 {
			// -1 will allocate new nsid
			err = SetNsIdByFd(NsFd(h), -1)
			if err != nil {
				return nil, errors.Wrapf(
					err, "failed to set ns id for fd #%d",
					NsFd(h),
				)
			}
			id, err = GetNsIdByFd(NsFd(h))
			if err != nil {
				return nil, errors.Wrapf(
					err, "failed to get newly assigned ns id for fd #%d", NsFd(h),
				)
			}
		}

		nsMap[id] = h
	}

	return nsMap, nil
}
