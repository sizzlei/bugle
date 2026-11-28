package slackbot

import (
	"log"

	"github.com/jmoiron/sqlx"
	_ "github.com/go-sql-driver/mysql"

	"harbinger/internal/secret"
)

// Store 는 slackbot_config 테이블 입출력을 담당합니다.
//
// bot_token 은 마스터 키로 암호화해 저장하고(secret.Seal), 읽을 때 복호화합니다(secret.Open).
// 이관 전 평문 값은 Open 이 그대로 돌려주며, 부팅 시 bootstrap.EncryptLegacyColumns 가 암호화합니다.
type Store struct {
	db *sqlx.DB
}

// NewStore 는 Store 의 생성자입니다.
func NewStore(db *sqlx.DB) *Store {
	return &Store{db: db}
}

// (수정) 'notice_store.go'에서 이동
// GetBotTokenByID는 ID로 'slackbot_config'에서 봇 토큰을 조회합니다.
func (s *Store) GetBotTokenByID(id uint64) (string, error) {
	var token string
	query := "SELECT bot_token FROM slackbot_config WHERE id = ? AND bot_token IS NOT NULL"
	
	err := s.db.Get(&token, query, id)
	if err != nil {
		log.Printf("[ERROR] GetBotTokenByID DB 에러 (ID: %d): %v", id, err)
		return "", err // (ErrNoRows 포함)
	}
	plain, err := secret.Open(token)
	if err != nil {
		log.Printf("[ERROR] GetBotTokenByID 토큰 복호화 실패 (ID: %d): %v", id, err)
		return "", err
	}
	return plain, nil
}

// --- (28단계 신규: 봇 CRUD) ---

// GetAllSlackbots는 모든 봇 목록을 반환합니다 (토큰 제외)
func (s *Store) GetAllSlackbots() ([]SlackbotConfig, error) {
	var bots []SlackbotConfig
	query := `
		SELECT 
			b.id, b.bot_name, b.created_at, b.updated_at, b.created_id,
			COALESCE(u.user_name, '(삭제된 사용자)') AS user_name
		FROM slackbot_config AS b
		LEFT JOIN users AS u ON b.created_id = u.id
		ORDER BY b.id DESC
	`
	err := s.db.Select(&bots, query)
	if err != nil {
		log.Printf("[ERROR] GetAllSlackbots DB 에러: %v", err)
		return nil, err
	}
	return bots, nil
}

// GetSlackbotByID는 (수정용) 봇 1개를 조회합니다 (토큰 포함)
func (s *Store) GetSlackbotByID(id uint64) (*SlackbotConfig, error) {
	var bot SlackbotConfig
	// 컬럼 명시 — SELECT * 는 테이블에 컬럼이 추가되면 sqlx 가 "missing destination name" 으로 실패
	query := "SELECT id, bot_name, bot_token, created_id, created_at, updated_at FROM slackbot_config WHERE id = ?"
	err := s.db.Get(&bot, query, id)
	if err != nil {
		log.Printf("[ERROR] GetSlackbotByID DB 에러: %v", err)
		return nil, err
	}
	if bot.BotToken, err = secret.OpenPtr(bot.BotToken); err != nil {
		log.Printf("[ERROR] GetSlackbotByID 토큰 복호화 실패 (ID: %d): %v", id, err)
		return nil, err
	}
	return &bot, nil
}

// CreateSlackbot은 새 봇을 DB에 INSERT합니다.
func (s *Store) CreateSlackbot(bot *SlackbotConfig) error {
	query := `
		INSERT INTO slackbot_config (bot_name, bot_token, created_id)
		VALUES (:bot_name, :bot_token, :created_id)
	`
	row, err := sealedCopy(bot)
	if err != nil {
		return err
	}
	_, err = s.db.NamedExec(query, row)
	if err != nil {
		log.Printf("[ERROR] CreateSlackbot DB 에러: %v", err)
		return err
	}
	return nil
}

// UpdateSlackbot은 봇 이름과 토큰을 수정합니다.
// bot_token이 nil이면(폼에서 빈 입력) 기존 토큰을 유지합니다 (COALESCE).
func (s *Store) UpdateSlackbot(bot *SlackbotConfig) error {
	query := `
		UPDATE slackbot_config
		SET
			bot_name  = COALESCE(:bot_name, bot_name),
			bot_token = COALESCE(:bot_token, bot_token)
		WHERE
			id = :id
	`
	row, err := sealedCopy(bot)
	if err != nil {
		return err
	}
	_, err = s.db.NamedExec(query, row)
	if err != nil {
		log.Printf("[ERROR] UpdateSlackbot DB 에러: %v", err)
		return err
	}
	return nil
}

// DeleteSlackbot은 ID로 봇을 삭제합니다.
func (s *Store) DeleteSlackbot(id uint64) error {
	query := "DELETE FROM slackbot_config WHERE id = ?"
	_, err := s.db.Exec(query, id)
	if err != nil {
		log.Printf("[ERROR] DeleteSlackbot DB 에러: %v", err)
		return err
	}
	return nil
}

// sealedCopy 는 bot_token 을 암호화한 사본을 만듭니다(호출자의 값은 평문 그대로 둠).
// 토큰이 nil(폼 빈 입력)이면 그대로 nil — UpdateSlackbot 의 COALESCE 가 기존 값을 유지합니다.
func sealedCopy(bot *SlackbotConfig) (*SlackbotConfig, error) {
	row := *bot
	sealed, err := secret.SealPtr(bot.BotToken)
	if err != nil {
		log.Printf("[ERROR] 봇 토큰 암호화 실패: %v", err)
		return nil, err
	}
	row.BotToken = sealed
	return &row, nil
}
