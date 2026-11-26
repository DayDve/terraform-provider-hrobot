package fake

import (
	"errors"
	"testing"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

const (
	testKey            = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILeueI3s3247LWYpNvbSH6QJJ3Nd/AGpIfL2W1q0UPqQ"
	testKeyFingerprint = "8f:b6:2e:86:52:20:b7:59:7b:5e:69:1f:22:7f:2c:d2"
)

func TestKeys(t *testing.T) {
	ctx := t.Context()
	c := client.New(client.Config{Endpoint: Start(t), Username: Username, Password: Password})

	if all, err := c.SSHKeys(ctx); err != nil || len(all) != 0 {
		t.Fatalf("SSHKeys() = %v, %v; want no keys", all, err)
	}
	created, err := c.CreateSSHKey(ctx, "me", testKey+" me@host\n")
	want := client.SSHKey{Name: "me", Fingerprint: testKeyFingerprint, Data: testKey}
	if err != nil || created != want {
		t.Fatalf("CreateSSHKey() = %+v, %v; want %+v", created, err, want)
	}
	if _, err := c.CreateSSHKey(ctx, "again", testKey); !hasStatus(err, 409) {
		t.Errorf("CreateSSHKey(duplicate) error = %v, want 409", err)
	}
	if _, err := c.CreateSSHKey(ctx, "junk", "not a key"); !hasStatus(err, 400) {
		t.Errorf("CreateSSHKey(junk) error = %v, want 400", err)
	}

	want.Name = "renamed"
	if got, err := c.RenameSSHKey(ctx, testKeyFingerprint, "renamed"); err != nil || got != want {
		t.Errorf("RenameSSHKey() = %+v, %v; want %+v", got, err, want)
	}
	if got, err := c.SSHKey(ctx, testKeyFingerprint); err != nil || got != want {
		t.Errorf("SSHKey() = %+v, %v; want %+v", got, err, want)
	}
	if all, err := c.SSHKeys(ctx); err != nil || len(all) != 1 || all[0] != want {
		t.Errorf("SSHKeys() = %+v, %v; want [%+v]", all, err, want)
	}

	if err := c.DeleteSSHKey(ctx, testKeyFingerprint); err != nil {
		t.Fatalf("DeleteSSHKey() = %v", err)
	}
	if _, err := c.SSHKey(ctx, testKeyFingerprint); !client.IsNotFound(err) {
		t.Errorf("SSHKey(deleted) error = %v, want 404", err)
	}
	if err := c.DeleteSSHKey(ctx, testKeyFingerprint); !client.IsNotFound(err) {
		t.Errorf("DeleteSSHKey(deleted) error = %v, want 404", err)
	}
}

func hasStatus(err error, status int) bool {
	var apiErr *client.Error
	return errors.As(err, &apiErr) && apiErr.Status == status
}
