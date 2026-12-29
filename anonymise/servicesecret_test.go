package anonymise

import (
	"strings"
	"testing"
)

// #2895: a Deezer login token stood in setup_log_prev of a public bundle.
func TestAMusicServiceTokenNeverLeavesInALog(t *testing.T) {
	const token = "abcDEF0123456789ghiJKL0123456789mnoPQR0123456789xy"
	for _, line := range []string{
		"STSCertified STSServer::OnMargeSourceList() source:DEEZER name:12345 secret:" + token + " secretType:token [up=129s]",
		"access_token=" + token,
		"refreshToken: " + token + ", expires 3600",
	} {
		for _, in := range []string{line, `{"setup_log_prev":"a\n` + line + `\nb"}`} {
			got := ScrubPII(in)
			if strings.Contains(got, token) || !strings.Contains(got, "<secret-redacted>") {
				t.Errorf("token survived in %q -> %q", in, got)
			}
			if strings.HasPrefix(in, "{") && !strings.HasSuffix(got, `\nb"}`) {
				t.Errorf("the rest of the document was eaten: %q", got)
			}
		}
	}
	for _, keep := range []string{"token: missing", "secretType:token [up=129s]", `"hasSecret": true, "secretType": "token"`, "token:<secret-redacted>"} {
		if got := MaskServiceSecrets(keep); got != keep {
			t.Errorf("%q became %q", keep, got)
		}
	}
}
