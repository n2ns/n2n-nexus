package relay

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPairingFileIsForThisUserAlone(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, Pairing{URL: "wss://relay.example", Token: "token", Name: "home"}); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(filepath.Join(dir, pairingFile), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	// Windows can render the same SID as an SDDL alias (e.g. LA on CI).
	want, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	if sd.String() != want.String() {
		t.Fatalf("access list %s, want %s", sd, want)
	}
}
