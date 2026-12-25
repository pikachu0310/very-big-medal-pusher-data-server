package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/pikachu0310/very-big-medal-pusher-data-server/internal/pkg/config"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/openapi/models"
)

// decodeUserIDParam は、URL で届いた user_id を元のユーザー名に戻す。
//
// ユーザー名は日本語や空白を含むことがあるので、送る側は Base64URL にして送る。
// 昔の送り方（生の名前のまま）も受け取れるよう、次の順で試す。
//  1. Base64 として戻せるなら、それを使う
//  2. だめなら URL エンコードを解いたものを使う
func decodeUserIDParam(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if decoded, ok := decodeBase64ID(trimmed); ok {
		return decoded, nil
	}
	decoded, err := url.QueryUnescape(trimmed)
	if err != nil {
		return "", err
	}
	return decoded, nil
}

// decodeBase64ID は、val が Base64 なら戻した文字列と true を返す。
//
// Base64 には書き方が4つある（URL 用の - _ か標準の + / か、末尾の = があるかないか）。
// 順に試し、「戻したものをもう一度 Base64 にすると元と同じになる」ときだけ採用する。
// こうすると、たまたま戻せてしまっただけの文字列をいくらか弾ける。
// ただし、生の名前がきれいな Base64 にも見える並びだと Base64 とみなされる点には注意。
func decodeBase64ID(val string) (string, bool) {
	encs := []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.StdEncoding,
	}
	normalizedVal := normalizeBase64(val)
	for _, enc := range encs {
		decoded, err := enc.DecodeString(val)
		if err != nil {
			continue
		}
		reencoded := enc.EncodeToString(decoded)
		if normalizeBase64(reencoded) == normalizedVal {
			return string(decoded), true
		}
	}
	return "", false
}

// normalizeBase64 は、Base64 の4つの書き方の違い（- と +、_ と /、末尾の =）をならす。
func normalizeBase64(val string) string {
	val = strings.ReplaceAll(val, "-", "+")
	val = strings.ReplaceAll(val, "_", "/")
	return strings.TrimRight(val, "=")
}

// buildSignedSaveData は、返すセーブを「Base64 にした JSON」と「その署名」の組にする。
//
// 署名は Base64 にした後の文字列そのものにかける。
// 受け取る側は、JSON に戻す前に同じ計算をして比べれば、途中で書き換えられていないと分かる。
func buildSignedSaveData(model *models.SaveDataV2) (*models.SignedSaveData, error) {
	payload, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString(payload)
	sig := signPayload(encoded, []byte(config.GetSecretKeyLoadV2()))

	return &models.SignedSaveData{
		Data: encoded,
		Sig:  sig,
	}, nil
}

// signPayload は HMAC-SHA256 の署名を16進の文字列で返す。
func signPayload(message string, secret []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}
