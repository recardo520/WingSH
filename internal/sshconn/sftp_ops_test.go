package sshconn

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/pkg/sftp"
	"wingsh/internal/protocol"
)

func TestClassifySFTPError(t *testing.T) {
	c := &Connection{done: make(chan struct{})}

	cases := []struct {
		name     string
		err      error
		wantCode string
		wantMsg  string
	}{
		{
			name:     "pkg_sftp_os_err_permission",
			err:      os.ErrPermission,
			wantCode: "PERMISSION_DENIED",
			wantMsg:  "远端权限不足",
		},
		{
			name:     "wrapped_os_err_permission",
			err:      fmt.Errorf("read dir: %w", os.ErrPermission),
			wantCode: "PERMISSION_DENIED",
			wantMsg:  "远端权限不足",
		},
		{
			name:     "status_error_permission_denied",
			err:      &sftp.StatusError{Code: 3},
			wantCode: "PERMISSION_DENIED",
			wantMsg:  "远端权限不足",
		},
		{
			name:     "status_error_generic_failure",
			err:      &sftp.StatusError{Code: 4},
			wantCode: "SFTP_ERROR",
			wantMsg:  "远端 SFTP 操作失败（可能因权限受限、目录非空或磁盘空间不足）",
		},
		{
			name:     "os_err_not_exist",
			err:      os.ErrNotExist,
			wantCode: "NOT_FOUND",
			wantMsg:  "远端路径不存在",
		},
		{
			name:     "status_error_unsupported",
			err:      &sftp.StatusError{Code: 8},
			wantCode: "CAPABILITY_UNSUPPORTED",
			wantMsg:  "远端 SFTP 服务端不支持此操作",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := c.classifySFTPError(tc.err)
			var pe *protocol.Error
			if !errors.As(got, &pe) {
				t.Fatalf("classifySFTPError(%v) = %T (%v), want *protocol.Error", tc.err, got, got)
			}
			if pe.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q", pe.Code, tc.wantCode)
			}
			if pe.Message != tc.wantMsg {
				t.Fatalf("message = %q, want %q", pe.Message, tc.wantMsg)
			}
		})
	}
}
