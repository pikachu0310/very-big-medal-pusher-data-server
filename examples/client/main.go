// examples/client は、VRChat のワールド（Udon#）の代わりに
// 手元のサーバーへ「セーブを送る → 読み戻す」を一往復する、学ぶ人向けの小さなプログラムです。
//
// サーバー側のコード（internal/handler）が何を確かめているかを、
// 送る側から読めるようにすることが目的です。サーバーの動きには関わりません。
//
// 使い方（サーバーを立ち上げたあとで）:
//
//	go run ./examples/client
//	go run ./examples/client -user "Alice" -playtime 120
//
// 鍵（-save-key / -load-key）の既定値は、サーバーが環境変数 SAVE / LOAD を
// 与えられなかったときに使う値（internal/pkg/config）と同じ "B" / "C" です。
// これは手元で試すための値で、本物の鍵ではありません。
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func main() {
	baseURL := flag.String("base", "http://localhost:8080/api", "サーバーの API の根元")
	userName := flag.String("user", "テスト ユーザー", "ユーザー名（VRChat の表示名にあたるもの）")
	playtime := flag.Int64("playtime", time.Now().Unix()%100000, "プレイ時間。同じユーザーで同じ値を二度送ると 409 になる")
	credit := flag.Int64("credit", 12345, "所持メダル数")
	saveKey := flag.String("save-key", "B", "セーブ用の鍵（サーバーの環境変数 SAVE と同じ値）")
	loadKey := flag.String("load-key", "C", "ロード用の鍵（サーバーの環境変数 LOAD と同じ値）")
	flag.Parse()

	if err := run(*baseURL, *userName, *playtime, *credit, *saveKey, *loadKey); err != nil {
		fmt.Fprintln(os.Stderr, "失敗:", err)
		os.Exit(1)
	}
}

func run(baseURL, userName string, playtime, credit int64, saveKey, loadKey string) error {
	// ------------------------------------------------------------------
	// 1. セーブデータを組み立てる
	// ------------------------------------------------------------------
	// キーの名前は ClientJsonKeyDefines.cs にあるものと同じ。
	// 大きくなりうる数（credit など）は、文字列で送っても数で送ってもサーバーは受け取れる。
	save := map[string]any{
		"version":    22,
		"playtime":   playtime,
		"credit":     fmt.Sprint(credit),
		"credit_all": fmt.Sprint(credit * 10),
		"l_achieve":  []string{"example_achievement"},
	}
	saveJSON, err := json.Marshal(save)
	if err != nil {
		return err
	}

	// ------------------------------------------------------------------
	// 2. URL に載せられる形にする（Base64URL、末尾の = なし）
	// ------------------------------------------------------------------
	// 日本語や空白を含む名前も、JSON の { } " も、これで英数字と - _ だけになる。
	data := base64.RawURLEncoding.EncodeToString(saveJSON)
	userID := base64.RawURLEncoding.EncodeToString([]byte(userName))

	// ------------------------------------------------------------------
	// 3. セーブ用の署名を作る
	// ------------------------------------------------------------------
	// (a) ユーザーごとの鍵 = HMAC-SHA256(鍵=SAVE, 本文=ユーザー名)   ← 16進にしない生のバイト列
	// (b) 署名             = HMAC-SHA256(鍵=(a), 本文="data=...&user_id=...") を16進にしたもの
	// 本文の並びは data → user_id の順で固定。sig 自身は入れない。
	userKey := hmacSHA256([]byte(saveKey), userName)
	signingStr := "data=" + escape(data) + "&user_id=" + escape(userID)
	saveSig := hex.EncodeToString(hmacSHA256(userKey, signingStr))

	query := signingStr + "&sig=" + saveSig

	// ------------------------------------------------------------------
	// 4. 保存せずに署名だけ確かめる → 保存する
	// ------------------------------------------------------------------
	// 保存も GET。データはすべて URL のクエリに載る。
	if err := get("署名だけ確かめる", baseURL+"/v4/data/verify?"+query, nil); err != nil {
		return err
	}
	if err := get("セーブを送る", baseURL+"/v4/data?"+query, nil); err != nil {
		return err
	}

	// ------------------------------------------------------------------
	// 5. 読み戻す
	// ------------------------------------------------------------------
	// ロード用の署名 = HMAC-SHA256(鍵=LOAD, 本文=ユーザー名) を16進にしたもの
	loadSig := hex.EncodeToString(hmacSHA256([]byte(loadKey), userName))
	var signed struct {
		Data string `json:"data"` // 標準の Base64 にした JSON
		Sig  string `json:"sig"`  // HMAC-SHA256(鍵=LOAD, 本文=data の文字列そのもの)
	}
	if err := get("最新のセーブを読む", baseURL+"/v4/users/"+userID+"/data?sig="+loadSig, &signed); err != nil {
		return err
	}

	// ------------------------------------------------------------------
	// 6. 返ってきたデータが途中で書き換えられていないか、受け取る側でも確かめる
	// ------------------------------------------------------------------
	wantSig := hex.EncodeToString(hmacSHA256([]byte(loadKey), signed.Data))
	if !hmac.Equal([]byte(wantSig), []byte(signed.Sig)) {
		return fmt.Errorf("返ってきたデータの署名が合わない")
	}
	fmt.Println("  返ってきたデータの署名: 合っている")

	loaded, err := base64.StdEncoding.DecodeString(signed.Data)
	if err != nil {
		return err
	}
	var got map[string]any
	if err := json.Unmarshal(loaded, &got); err != nil {
		return err
	}
	fmt.Printf("  読み戻した値: playtime=%v credit=%v credit_all=%v l_achieve=%v\n",
		got["playtime"], got["credit"], got["credit_all"], got["l_achieve"])

	// ------------------------------------------------------------------
	// 7. 同じものをもう一度送ると、重複として断られる（409）
	// ------------------------------------------------------------------
	err = get("同じセーブをもう一度送る", baseURL+"/v4/data?"+query, nil)
	if err == nil {
		return fmt.Errorf("二度目の送信が断られなかった")
	}
	fmt.Println("  （409 で断られるのが正しい動き）")
	return nil
}

// hmacSHA256 は HMAC-SHA256 の生のバイト列を返す。
func hmacSHA256(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}

// escape はサーバーが署名の本文を作るときと同じ変換をする
// （空白は + ではなく %20 にする）。
func escape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// get は GET を送り、結果を一行で表示する。200 以外はエラーにする。
func get(label, rawURL string, out any) error {
	resp, err := http.Get(rawURL)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	shown := strings.TrimSpace(string(body))
	if len(shown) > 80 {
		shown = shown[:80] + "..."
	}
	fmt.Printf("%s: %d %s\n", label, resp.StatusCode, shown)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", label, resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}
