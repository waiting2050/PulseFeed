//go:build integration

// setup_integration_test.go 提供集成测试的统一环境：
// 每次运行创建独立的 MySQL schema（跑完即删），并实际连通 Redis 与 RabbitMQ。
//
// 运行方式（在 apps/api 目录下）：
//
//	PULSEFEED_IT_MYSQL_DSN='root:pulsefeed-root@tcp(127.0.0.1:3307)/?charset=utf8mb4&parseTime=True&loc=Local' \
//	PULSEFEED_IT_REDIS_ADDR='127.0.0.1:6380' \
//	PULSEFEED_IT_RABBITMQ_URL='amqp://pulsefeed:pulsefeed@127.0.0.1:5673/' \
//	go test -tags=integration ./test/integration -v -count=1
//
// PULSEFEED_IT_REDIS_DB 选择专用逻辑库（1–15，默认 15），不可与业务共用。
// Windows PowerShell 用 $env:PULSEFEED_IT_MYSQL_DSN='...' 逐条设置。
// 默认值对应 apps/docker-compose.yml 的默认宿主端口；若端口被占用，用临时 .env 换端口后同步覆盖上述环境变量。
// 排障：连接失败时先 `docker compose ps` 确认 mysql/redis/rabbitmq 为 healthy；
// 若报 CREATE DATABASE 权限不足，DSN 需使用 root 账号（默认值即 root）。
package integration

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	amqp "github.com/rabbitmq/amqp091-go"
	redis "github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	infraaccount "pulsefeed/internal/infra/persistence/account"
	infraclip "pulsefeed/internal/infra/persistence/clip"
	infraembedding "pulsefeed/internal/infra/persistence/embedding"
	infraimpression "pulsefeed/internal/infra/persistence/impression"
	infraaction "pulsefeed/internal/infra/persistence/interaction"
	infraoutbox "pulsefeed/internal/infra/persistence/outbox"
	infraplayback "pulsefeed/internal/infra/persistence/playback"
	infrarelation "pulsefeed/internal/infra/persistence/relation"
	infraupload "pulsefeed/internal/infra/persistence/upload"
)

const (
	defaultMySQLDSN = "root:pulsefeed-root@tcp(127.0.0.1:3307)/?charset=utf8mb4&parseTime=True&loc=Local"
	defaultRedis    = "127.0.0.1:6380"
	defaultMQURL    = "amqp://pulsefeed:pulsefeed@127.0.0.1:5673/"
)

// testDB 是本次运行独占 schema 的 GORM 连接，所有集成测试共享。
var testDB *gorm.DB

// testSchema 记录独立 schema 名，供断言输出与清理使用。
var testSchema string

var integrationRedisDB int

func TestMain(m *testing.M) { os.Exit(runIntegration(m)) }

func runIntegration(m *testing.M) (code int) {
	index, parseErr := strconv.Atoi(envOr("PULSEFEED_IT_REDIS_DB", "15"))
	if parseErr != nil || index < 1 || index > 15 {
		fmt.Fprintln(os.Stderr, "PULSEFEED_IT_REDIS_DB must be 1..15")
		return 1
	}
	integrationRedisDB = index
	dsn := envOr("PULSEFEED_IT_MYSQL_DSN", defaultMySQLDSN)
	redisAddr := envOr("PULSEFEED_IT_REDIS_ADDR", defaultRedis)
	mqURL := envOr("PULSEFEED_IT_RABBITMQ_URL", defaultMQURL)

	if err := checkRedis(redisAddr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := checkRabbitMQ(mqURL); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "解析 PULSEFEED_IT_MYSQL_DSN 失败: %v\n", err)
		return 1
	}
	testSchema = fmt.Sprintf("pulsefeed_it_%d", time.Now().UnixNano())

	serverDB, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		fmt.Fprintf(os.Stderr, "连接 MySQL 失败: %v\n", err)
		return 1
	}
	if pool, e := serverDB.DB(); e == nil {
		defer pool.Close()
	}
	if err := serverDB.Exec("CREATE DATABASE `" + testSchema + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci").Error; err != nil {
		fmt.Fprintf(os.Stderr, "创建独立 schema %s 失败: %v\n", testSchema, err)
		return 1
	}

	defer func() {
		if err := serverDB.Exec("DROP DATABASE `" + testSchema + "`").Error; err != nil {
			fmt.Fprintf(os.Stderr, "清理 schema %s 失败: %v\n", testSchema, err)
			code = 1
		}
	}()
	schemaCfg := *cfg
	schemaCfg.DBName = testSchema
	db, err := gorm.Open(mysql.Open(schemaCfg.FormatDSN()), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		fmt.Fprintf(os.Stderr, "连接独立 schema 失败: %v\n", err)
		return 1
	}
	if sqlDB, e := db.DB(); e == nil {
		defer sqlDB.Close()
	}
	models := []any{
		&infraclip.ClipModel{},
		&infraclip.ClipStatsModel{},
		&infraaccount.UserModel{},
		&infraaccount.UserProfileModel{},
		&infraaccount.RefreshTokenModel{},
		&infraimpression.PlayEventModel{},
		&infraimpression.ImpressionModel{},
		&infraembedding.ClipEmbeddingModel{},
		&infraaction.ActionModel{},
		&infraaction.ActionReceipt{},
		&infraaction.CommentModel{},
		&infraplayback.QoSReportModel{},
		&infraoutbox.EventModel{},
		&infrarelation.FollowModel{},
		&infrarelation.UserStatsModel{},
		// 分片上传：会话与分片元数据；集成测试只在本独立 schema 内建表。
		&infraupload.SessionModel{},
		&infraupload.PartModel{},
	}
	if err := db.AutoMigrate(models...); err != nil {
		fmt.Fprintf(os.Stderr, "独立 schema 建表失败: %v\n", err)
		return 1
	}
	testDB = db

	fmt.Printf("integration env ready: schema=%s redis=%s db=%d rabbitmq=ready\n", testSchema, redisAddr, integrationRedisDB)

	return m.Run()
}

// envOr 读取环境变量，缺失时回退默认值。
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// checkRedis 真实连接并 PING Redis，启动前检查依赖。
func checkRedis(addr string) error {
	client := redis.NewClient(&redis.Options{Addr: addr, DB: integrationRedisDB})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("Redis 不可用（%s）: %w", addr, err)
	}
	return nil
}

// checkRabbitMQ 真实建立 AMQP 连接后立即关闭，验证 MQ 可达。
func checkRabbitMQ(url string) error {
	conn, err := amqp.Dial(url)
	if err != nil {
		return fmt.Errorf("RabbitMQ 不可用: %w", err)
	}
	return conn.Close()
}

// uniqueKey 为每次运行生成互不冲突的 idempotency key / event_id。
func uniqueKey(prefix string) string {
	return fmt.Sprintf("%s-%s", prefix, testSchema)
}

// seedClip 写入一条可见 clip 并返回其 ID；不创建计数行（LEFT JOIN 缺失按 0 处理）。
func seedClip(t *testing.T, creatorID int64, title string, publishedAt time.Time, status int) int64 {
	t.Helper()
	model := &infraclip.ClipModel{
		CreatorID:      creatorID,
		Title:          title,
		VideoURL:       "https://cdn.example.com/it.mp4",
		Status:         status,
		IdempotencyKey: uniqueKey(title),
		PublishedAt:    publishedAt,
	}
	if err := testDB.Create(model).Error; err != nil {
		t.Fatalf("写入 clip 失败: %v", err)
	}
	return model.ID
}
