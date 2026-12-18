// SPDX-License-Identifier: GPL-2.0-or-later
package core

import (
	"errors"
	"os"
	"syscall"
)

var ErrOperationBusy = errors.New("another Tailscale VPN operation is in progress")

// The root-owned /run directory prevents an unprivileged user replacing this
// lock. Keep the file; unlinking a flock inode permits a second lock holder.
func AcquireOperation() (*os.File, error) {
	f, err := os.OpenFile("/run/nm-tailscale-operation.lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrOperationBusy
		}
		return nil, err
	}
	return f, nil
}

func adoptionPath(id string) (string, error) {
	if !ValidID(id) {
		return "", ErrMissing
	}
	return "/run/nm-tailscale-adopt-" + id, nil
}

// MarkAdoption and ConsumeAdoption are used while holding AcquireOperation.
// Keep pending markers until a Connect consumes them: a delayed NM activation
// must not silently turn into a request to bring a stopped tailnet back up.
func MarkAdoption(id string) error {
	path, err := adoptionPath(id)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func ConsumeAdoption(id string) (bool, error) {
	path, err := adoptionPath(id)
	if err != nil {
		return false, err
	}
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
