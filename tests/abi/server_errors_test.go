package abi_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/server"
)

func TestServerErrorsShareFailureSentinels(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want error
	}{
		{&server.HostError{Status: abi.HostLimitCount}, server.ErrLimit},
		{&server.HostError{Status: abi.HostLimitTime}, server.ErrLimit},
		{&server.HostError{Status: abi.HostLimitOutput}, server.ErrLimit},
		{&server.HostError{Status: abi.HostLimitSize}, server.ErrLimit},
		{&server.HostError{Status: abi.HostInvalid}, server.ErrInvalid},
		{&server.HostError{Status: abi.HostNotFound}, fs.ErrNotExist},
		{&server.HostError{Status: abi.HostPermission}, fs.ErrPermission},
		{&server.HostError{Status: abi.HostFailed}, nil},
		{&server.HTTPError{Kind: server.KindLimit}, server.ErrLimit},
		{&server.HTTPError{Kind: server.KindInvalid}, server.ErrInvalid},
		{&server.HTTPError{Kind: server.KindTimeout}, server.ErrTimeout},
		{&server.HTTPError{Kind: server.KindNetwork}, server.ErrNetwork},
	} {
		for _, target := range []error{server.ErrLimit, server.ErrInvalid, server.ErrTimeout, server.ErrNetwork, fs.ErrNotExist, fs.ErrPermission} {
			if got := errors.Is(tc.err, target); got != (target == tc.want) {
				t.Errorf("errors.Is(%#v, %#v) = %v", tc.err, target, got)
			}
		}
	}
}
