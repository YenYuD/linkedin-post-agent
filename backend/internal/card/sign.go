package card

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"time"
)

func mac(secret []byte, postID, exp string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(postID + "|" + exp))
	return m.Sum(nil)
}

// SignURL builds a link that downloads a post's card without logging in, until exp.
func SignURL(secret []byte, base, postID string, exp time.Time) string {
	e := strconv.FormatInt(exp.Unix(), 10)
	q := url.Values{"exp": {e}, "sig": {hex.EncodeToString(mac(secret, postID, e))}}
	return base + "/api/public/cards/" + url.PathEscape(postID) + "?" + q.Encode()
}

func VerifySig(secret []byte, postID, exp, sig string, now time.Time) bool {
	e, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || now.Unix() > e {
		return false
	}
	got, err := hex.DecodeString(sig)
	return err == nil && hmac.Equal(got, mac(secret, postID, exp))
}
