package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/internal/domain"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/internal/pkg/config"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/openapi/models"
)

const (
	// 統計データのキャッシュキー（v4用）
	statisticsCacheV4Key = "v4_stats"

	// 実績取得率のキャッシュキー
	achievementRatesCacheKey = "v4_achievements_rates"
)

// GetV4Data は v4 エンドポイントでセーブデータを保存する
//
// 名前が Get なのは、保存も HTTP の GET で受けるから（関数名は openapi.yaml から自動で決まる）。
// params には URL のクエリ ?data=…&user_id=…&sig=… が入っている。
//
// 流れ: ユーザー名を戻す → 署名を確かめる → JSON を読む → 重複を断る → 残す。
// 途中でだめなら、その場で 400 / 401 / 409 / 500 を返して終わる。
func (h *Handler) GetV4Data(ctx echo.Context, params models.GetV4DataParams) error {
	userID, err := decodeUserIDParam(params.UserId)
	if err != nil {
		return ctx.String(http.StatusBadRequest, "invalid user_id")
	}
	if userID == "" {
		return ctx.String(http.StatusBadRequest, "missing user_id")
	}

	// クエリパラメータを正しい順序で構築して署名検証を行う
	// 送る側が署名した文字列と1文字も違わないものを、ここで作り直す。
	//  - 並びは data → user_id の順（sig 自身は入れない）
	//  - 値は届いたまま（Base64 のまま）を URL エンコードする
	//  - Go の QueryEscape は空白を "+" にするので、"%20" にそろえる
	dataEncoded := strings.ReplaceAll(url.QueryEscape(params.Data), "+", "%20")
	userIdEncoded := strings.ReplaceAll(url.QueryEscape(params.UserId), "+", "%20")
	signingStr := "data=" + dataEncoded + "&user_id=" + userIdEncoded

	// 署名検証
	// 鍵はユーザーごとに違う（generateUserSecretV4）。
	// data と user_id の両方に署名がかかるので、どちらかを書き換えると合わなくなる。
	if !verifySignature(signingStr, params.Sig, generateUserSecretV4(userID)) {
		return ctx.String(http.StatusUnauthorized, "invalid signature")
	}

	// JSON 部分をパース
	// 署名を先に確かめ、通ったものだけを読む。
	sd, err := domain.ParseSaveData(params.Data)
	if err != nil {
		return ctx.String(http.StatusBadRequest, err.Error())
	}

	// 重複チェック
	// 同じユーザーの同じ playtime はもう残してある、とみなして 409 を返す。
	// 同じ URL が二度届いても、セーブが二重に積まれない。
	exists, err := h.repo.ExistsSameSave(ctx.Request().Context(), userID, sd.Playtime)
	if err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}
	if exists {
		return ctx.String(http.StatusConflict, "duplicate save data")
	}

	// 保存（v2_save_data に保存し、v3_user_latest_save_data を更新）
	// ユーザー名は JSON の中の値ではなく、署名で確かめた user_id のほうを使う。
	sd.UserId = userID
	if err := h.repo.InsertSaveV4(ctx.Request().Context(), sd); err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}

	return ctx.JSON(http.StatusOK, "success")
}

// GetV4DataVerify は v4 セーブデータの署名検証のみを行う
// 保存はしないので、送る側の署名の作り方が合っているかを安全に試せる。
func (h *Handler) GetV4DataVerify(ctx echo.Context, params models.GetV4DataVerifyParams) error {
	userID, err := decodeUserIDParam(params.UserId)
	if err != nil {
		return ctx.String(http.StatusBadRequest, "invalid user_id")
	}
	if userID == "" {
		return ctx.String(http.StatusBadRequest, "missing user_id")
	}
	if params.Data == "" {
		return ctx.String(http.StatusBadRequest, "missing data")
	}
	if params.Sig == "" {
		return ctx.String(http.StatusBadRequest, "missing signature")
	}

	dataEncoded := strings.ReplaceAll(url.QueryEscape(params.Data), "+", "%20")
	userIdEncoded := strings.ReplaceAll(url.QueryEscape(params.UserId), "+", "%20")
	signingStr := "data=" + dataEncoded + "&user_id=" + userIdEncoded

	if !verifySignature(signingStr, params.Sig, generateUserSecretV4(userID)) {
		return ctx.String(http.StatusUnauthorized, "invalid signature")
	}

	return ctx.JSON(http.StatusOK, models.SignatureVerifyResponse{Valid: true})
}

// GetV4UsersUserIdData は v4 エンドポイントでユーザーの最新セーブデータを取得する
//
// userId は URL の道の一部（/v4/users/{user_id}/data）で、届いたままの文字列。
// 返すのは { data, sig }。data は JSON を標準の Base64 にしたもの、sig はその署名。
func (h *Handler) GetV4UsersUserIdData(
	ctx echo.Context,
	userId string,
	params models.GetV4UsersUserIdDataParams,
) error {
	decodedUserID, err := decodeUserIDParam(userId)
	if err != nil {
		return ctx.String(http.StatusBadRequest, "invalid user_id")
	}
	if decodedUserID == "" {
		return ctx.String(http.StatusBadRequest, "missing user_id")
	}

	// 署名必須
	if params.Sig == "" {
		return ctx.String(http.StatusBadRequest, "missing signature")
	}
	if !verifyUserSignatureV4(userId, decodedUserID, params.Sig) {
		return ctx.String(http.StatusUnauthorized, "invalid signature")
	}

	// 最新セーブデータ取得（v2_save_data を参照）
	// まず戻した名前で探し、1行もなければ、届いたままの文字列でも探す
	// （Base64 にせず生の名前で送っていた頃のセーブを見つけるため）。
	sd, err := h.repo.GetLatestSave(ctx.Request().Context(), decodedUserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) && userId != "" && userId != decodedUserID {
			sd, err = h.repo.GetLatestSave(ctx.Request().Context(), userId)
		}
		if err != nil {
			return ctx.String(http.StatusNotFound, err.Error())
		}
	}

	// OpenAPI モデル化 & 返却
	model := sd.ToModel()
	signed, err := buildSignedSaveData(model)
	if err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}
	return ctx.JSON(http.StatusOK, signed)
}

// GetV4UsersUserIdDataVerify はロード用の署名検証のみを行う
func (h *Handler) GetV4UsersUserIdDataVerify(
	ctx echo.Context,
	userId string,
	params models.GetV4UsersUserIdDataVerifyParams,
) error {
	decodedUserID, err := decodeUserIDParam(userId)
	if err != nil {
		return ctx.String(http.StatusBadRequest, "invalid user_id")
	}
	if decodedUserID == "" {
		return ctx.String(http.StatusBadRequest, "missing user_id")
	}

	if params.Sig == "" {
		return ctx.String(http.StatusBadRequest, "missing signature")
	}
	if !verifyUserSignatureV4(userId, decodedUserID, params.Sig) {
		return ctx.String(http.StatusUnauthorized, "invalid signature")
	}

	return ctx.JSON(http.StatusOK, models.SignatureVerifyResponse{Valid: true})
}

// GetV4Statistics は v4 エンドポイントで最適化された統計データを返す
func (h *Handler) GetV4Statistics(ctx echo.Context) error {
	// キャッシュから取得
	stats, err := h.statisticsCacheV4.Get(ctx.Request().Context(), statisticsCacheV4Key)
	if err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}

	return ctx.JSON(http.StatusOK, stats)
}

// GetV4AchievementsRates は v4 エンドポイントで実績取得率を返す
func (h *Handler) GetV4AchievementsRates(ctx echo.Context) error {
	rates, err := h.achievementRatesCache.Get(ctx.Request().Context(), achievementRatesCacheKey)
	if err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}

	return ctx.JSON(http.StatusOK, rates)
}

// GetV4UsersUserIdSaves は v4 エンドポイントでユーザーのセーブ履歴を返す
func (h *Handler) GetV4UsersUserIdSaves(
	ctx echo.Context,
	userId string,
	params models.GetV4UsersUserIdSavesParams,
) error {
	decodedUserID, err := decodeUserIDParam(userId)
	if err != nil {
		return ctx.String(http.StatusBadRequest, "invalid user_id")
	}
	if decodedUserID == "" {
		return ctx.String(http.StatusBadRequest, "missing user_id")
	}

	// 署名必須
	if params.Sig == "" {
		return ctx.String(http.StatusBadRequest, "missing signature")
	}
	if !verifyUserSignatureV4(userId, decodedUserID, params.Sig) {
		return ctx.String(http.StatusUnauthorized, "invalid signature")
	}

	// limit/before の整形
	// 一度に返す数は 1〜100 に収める（外から大きな数を指定されても DB を重くしない）。
	limit := 20
	if params.Limit != nil {
		limit = *params.Limit
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}

	entries, hasMore, err := h.repo.GetSaveHistory(ctx.Request().Context(), decodedUserID, limit, params.Before)
	if err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}
	if len(entries) == 0 && userId != "" && userId != decodedUserID {
		entries, hasMore, err = h.repo.GetSaveHistory(ctx.Request().Context(), userId, limit, params.Before)
		if err != nil {
			return ctx.String(http.StatusInternalServerError, err.Error())
		}
	}

	resp := models.SaveHistoryResponse{
		Items: &entries,
	}
	// 続きがあるときは、最後の行の日時を next_before として返す。
	// 次の要求で before にこの値を渡すと、その続きから読める。
	if hasMore && len(entries) > 0 && entries[len(entries)-1].UpdatedAt != nil {
		resp.NextBefore = entries[len(entries)-1].UpdatedAt
	}

	return ctx.JSON(http.StatusOK, resp)
}

// GetV4UsersUserIdAchievementsHistory は v4 エンドポイントでアチーブメント履歴を返す
func (h *Handler) GetV4UsersUserIdAchievementsHistory(
	ctx echo.Context,
	userId string,
	params models.GetV4UsersUserIdAchievementsHistoryParams,
) error {
	decodedUserID, err := decodeUserIDParam(userId)
	if err != nil {
		return ctx.String(http.StatusBadRequest, "invalid user_id")
	}
	if decodedUserID == "" {
		return ctx.String(http.StatusBadRequest, "missing user_id")
	}

	if params.Sig == "" {
		return ctx.String(http.StatusBadRequest, "missing signature")
	}
	if !verifyUserSignatureV4(userId, decodedUserID, params.Sig) {
		return ctx.String(http.StatusUnauthorized, "invalid signature")
	}

	limit := 500
	if params.Limit != nil {
		limit = *params.Limit
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 2000 {
		limit = 2000
	}

	entries, total, err := h.repo.GetAchievementUnlockHistory(ctx.Request().Context(), decodedUserID, limit)
	if err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}
	if total == 0 && len(entries) == 0 && userId != "" && userId != decodedUserID {
		entries, total, err = h.repo.GetAchievementUnlockHistory(ctx.Request().Context(), userId, limit)
		if err != nil {
			return ctx.String(http.StatusInternalServerError, err.Error())
		}
	}

	resp := models.AchievementUnlockHistoryResponse{
		Items: &entries,
	}
	if total >= 0 {
		resp.Total = &total
	}

	return ctx.JSON(http.StatusOK, resp)
}

// GetV4StatisticsMedalsTimeseries は世界のメダル総量推移を返す
func (h *Handler) GetV4StatisticsMedalsTimeseries(ctx echo.Context, params models.GetV4StatisticsMedalsTimeseriesParams) error {
	days := 30
	if params.Days != nil {
		days = *params.Days
	}
	if days < 1 {
		days = 1
	}
	if days > 180 {
		days = 180
	}

	// 日数をそのままキャッシュのキーにする（days=30 と days=7 は別々に覚える）。
	resp, err := h.medalTimeseriesCache.Get(ctx.Request().Context(), strconv.Itoa(days))
	if err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}

	return ctx.JSON(http.StatusOK, resp)
}

// GetV4StatisticsSavesActivity はセーブ投稿の時間別推移を返す
func (h *Handler) GetV4StatisticsSavesActivity(ctx echo.Context, params models.GetV4StatisticsSavesActivityParams) error {
	hours := 168
	if params.Hours != nil {
		hours = *params.Hours
	}
	if hours < 1 {
		hours = 1
	}
	if hours > 720 {
		hours = 720
	}

	resp, err := h.saveActivityCache.Get(ctx.Request().Context(), strconv.Itoa(hours))
	if err != nil {
		return ctx.String(http.StatusInternalServerError, err.Error())
	}

	return ctx.JSON(http.StatusOK, resp)
}

// generateUserSecretV4 は v4 用のユーザーシークレットを生成する
//
// ユーザーごとの鍵 = HMAC-SHA256(鍵=SAVE, 本文=ユーザー名)。16進にせず、生の32バイトのまま鍵に使う。
// セーブの署名は、この鍵で作る。ユーザーごとに鍵が違うので、
// あるユーザーの署名を別のユーザーのセーブに使い回せない。
func generateUserSecretV4(userID string) []byte {
	h := hmac.New(sha256.New, []byte(config.GetSecretKeySaveV2()))
	h.Write([]byte(userID))
	return h.Sum(nil)
}
