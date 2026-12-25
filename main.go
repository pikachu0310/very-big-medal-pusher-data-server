package main

import (
	_ "embed"
	"fmt"
	"net/http"
	"os"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/jmoiron/sqlx"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	echolog "github.com/labstack/gommon/log"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/internal/handler"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/internal/migration"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/internal/pkg/config"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/internal/repository"
	"github.com/pikachu0310/very-big-medal-pusher-data-server/openapi"
)

// openapi.yaml を実行ファイルの中に埋め込む（/api/openapi.yaml でそのまま配るため）。
//
//go:embed openapi/openapi.yaml
var openapiYAML []byte

// swaggerHTML は Swagger UI のページ。画面の部品は CDN から読み込む。
// %s には、このサーバー自身が配る openapi.yaml の場所が入る。
const swaggerHTML = `<!doctype html>
<html>
<head>
  <meta charset="UTF-8">
  <title>Swagger UI</title>
  <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script src="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui-standalone-preset.js"></script>
  <script>
    window.onload = () => {
      SwaggerUIBundle({
        dom_id: '#swagger-ui',
        urls: [
          {url: '%s', name: 'local'},
          {url: 'https://push.trap.games/api/openapi.yaml', name: 'prod'},
          {url: 'https://push-test.trap.games/api/openapi.yaml', name: 'staging'}
        ],
        layout: 'StandaloneLayout',
        presets: [SwaggerUIBundle.presets.apis, SwaggerUIStandalonePreset],
      });
    };
  </script>
</body>
</html>`

// main は起動の流れそのもの。上から順に:
//  1. API の約束（OpenAPI）を読む
//  2. ミドルウェアを付ける（落ちても立ち直る、要求のログを残す）
//  3. DB につなぎ、まだ当たっていない migration を当てる
//  4. repository（SQL）→ handler（入口の処理）の順に組み立て、入口を登録する
//  5. 待ち受けを始める
func main() {
	e := echo.New()
	e.Logger.SetOutput(os.Stdout)
	e.Logger.SetLevel(echolog.INFO)
	e.Logger.SetHeader("${time_rfc3339} ${level} ")

	swagger, err := openapi.GetSwagger()
	if err != nil {
		e.Logger.Fatal("Error loading swagger spec\n: %s", err)
	}

	// すべての入口を /api の下に置く（例: /api/ping）。
	baseURL := "/api"
	swagger.Servers = openapi3.Servers{&openapi3.Server{URL: baseURL}}

	// middlewares
	e.Use(middleware.Recover())
	e.Use(handler.RequestLogMiddleware(baseURL))
	// OpenAPI の約束どおりの要求かを自動で確かめるミドルウェアは、使っていない（コメントアウトのまま）。
	// 必要な確かめは、それぞれの handler の中で行っている。
	//e.Use(oapimiddleware.OapiRequestValidator(swagger))

	// connect to database
	db, err := sqlx.Connect("mysql", config.MySQL().FormatDSN())
	if err != nil {
		e.Logger.Fatal(err)
	}
	defer func() {
		_ = db.Close()
	}()

	// migrate tables
	// 起動のたびに internal/migration/*.sql を番号順に見て、まだの分だけ当てる。
	if err := migration.MigrateTables(db.DB); err != nil {
		e.Logger.Fatal(err)
	}

	// setup repository
	repo := repository.New(db)

	// setup routes
	// openapi.RegisterHandlersWithBaseURL は openapi.yaml から自動で作られた関数で、
	// 「どの URL が Handler のどのメソッドを呼ぶか」をまとめて登録する。
	h := handler.New(repo)
	openapi.RegisterHandlersWithBaseURL(e, h, baseURL)

	// expose OpenAPI and Swagger UI
	e.GET(baseURL+"/openapi.yaml", func(c echo.Context) error {
		return c.Blob(http.StatusOK, "application/yaml", openapiYAML)
	})
	e.GET("/swagger", func(c echo.Context) error {
		return c.Redirect(http.StatusFound, "/swagger/index.html")
	})
	e.GET("/swagger/index.html", func(c echo.Context) error {
		html := fmt.Sprintf(swaggerHTML, baseURL+"/openapi.yaml")
		return c.HTML(http.StatusOK, html)
	})

	e.Logger.Fatal(e.Start(config.AppAddr()))
}
