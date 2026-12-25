package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/pikachu0310/very-big-medal-pusher-data-server/internal/pkg/config"
)

// このファイルは「届いた要求が、鍵を知っている相手（ワールド）からのものか」を確かめる。
//
// しくみは HMAC-SHA256。送る側と受ける側が同じ鍵を持ち、
// 「鍵 + 本文」から決まる値（署名）を送る側が付け、受ける側が計算し直して比べる。
// 鍵を知らないと正しい署名を作れず、本文を1文字でも変えると署名が合わなくなる。

// verifySignature は、data に対する署名 sig が secret で作られたものかを確かめる。
// セーブを送る入口で使う。署名は16進の小文字で届く。
//
// 比べるのに == ではなく hmac.Equal を使うのは、
// 「どこまで合っていたか」が比べる時間の差から漏れないようにするため。
func verifySignature(data, sig string, secret []byte) bool {
	if bypassSignature(sig) {
		return true
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(data))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(sig))
}

// verifyUserSignature は、読むための署名を確かめる。
// 署名検証：sig == HMAC-SHA256( key=<LoadSecret>, msg=userID )
// こちらは大文字と小文字の違いを気にしない（strings.EqualFold）。
func verifyUserSignature(userID, sig string) bool {
	if bypassSignature(sig) {
		return true
	}
	secret := []byte(config.GetSecretKeyLoadV2())

	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(userID))
	expected := hex.EncodeToString(mac.Sum(nil))

	return strings.EqualFold(sig, expected)
}

// verifyUserSignatureV4 tries both decoded and raw user_id to keep compatibility with
// clients that sign either representation.
func verifyUserSignatureV4(rawUserID, decodedUserID, sig string) bool {
	if decodedUserID != "" && verifyUserSignature(decodedUserID, sig) {
		return true
	}
	if rawUserID != "" && rawUserID != decodedUserID {
		return verifyUserSignature(rawUserID, sig)
	}
	return false
}

// bypassSignature は、sig が合言葉（SIGNATURE_BYPASS_TOKEN）と同じなら true を返す。
// 合言葉が設定されていなければ、いつも false。
func bypassSignature(sig string) bool {
	token := config.GetSignatureBypassToken()
	if token == "" || sig == "" {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(token))
}
