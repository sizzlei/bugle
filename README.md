# Harbinger

> Slack 채널 그룹 · Block Kit 템플릿을 묶어 정해진 날짜 · 시각에 공지를 자동 발송하는 공지 스케줄러.

단일 바이너리 Go 서비스(Fiber + MySQL)입니다. 외부 의존은 **MySQL 메타DB** 와 **Slack API** 뿐이며 AWS 등 클라우드 의존이 없습니다.
첫 실행은 **설치(Setup) 위저드**로 시작합니다 — 패스프레이즈로 DB 접속 정보를 암호화 저장하고, 빈 DB 면 스키마를 만듭니다.

---

## 1. 핵심 흐름

1. **설치** — 설정 파일이 없으면 Setup 모드로 기동 → 1회용 토큰으로 `/setup` 접속 → 메타DB · 서비스 계정 · 설치 계정 · 초기 관리자 · 패스프레이즈 입력 → DB · 스키마 · 서비스 계정 생성 → `./data/config.enc.json` 작성 후 종료
2. **정상 기동** — `HARBINGER_CONFIG_PASSPHRASE` 로 설정 파일 복호화 → 메타DB 연결 → 데이터 암호화 마스터 키 준비
3. **준비** — 관리자가 Slack 봇(토큰) · 채널 · 채널 그룹 · 템플릿 등록
4. **공지 등록** — 템플릿 + 채널 그룹 + 기간 · 시각 · 간격 + 멘션 옵션 + 본문 변수, 본인 DM 테스트 발송
5. **발송** — 스케줄러가 매분 0초 발송 대상을 조회해 채널마다 보내고 채널 단위로 이력을 남김

---

## 2. 기능별 요구사항

각 요구사항은 `FR-<영역>-<번호>` 로 식별합니다. Notion 문서와 같은 번호를 씁니다.

### 2.1 설치 · 부팅 (SETUP)

| ID | 요구사항 |
|----|----------|
| FR-SETUP-01 | 설정 파일이 없거나 Setup 미완료면 Setup 모드로 기동한다. 1회용 토큰(32바이트)을 stderr 에 출력하고, 토큰이 맞는 요청에만 `/setup` 화면 · API 를 연다. Setup 모드에서는 `/setup` · `/public` · `/health` 외 경로를 503 으로 막는다. |
| FR-SETUP-02 | 계정 2종을 입력받는다 — 서비스 계정(운영, DML 만, 설정 파일에 암호화 저장) · 설치 계정(DDL, 선택). 설치 계정은 그 요청 안에서만 쓰고 설정 파일 · DB · 로그에 남기지 않으며, 처리 후 서버 메모리에서 지운다. |
| FR-SETUP-03 | 연결 테스트로 DB 상태를 분류한다 — `missing`(DB 없음) · `empty`(테이블 없음) · `populated`(Harbinger 스키마 있음) · `foreign`(다른 시스템 테이블만 있음, 거부). |
| FR-SETUP-04 | 설치 계정으로 DB 가 없으면 만들고, 빈 DB 면 바이너리에 내장한 스키마(`migrations/0001_init.sql`)를 생성한다. 이전 버전 DB 에 `system_settings` 만 없으면 그 테이블만 만든다. |
| FR-SETUP-05 | 선택 시 설치 계정으로 서비스 계정을 만들고(`CREATE USER IF NOT EXISTS`) 메타DB 에 `SELECT · INSERT · UPDATE · DELETE` 만 부여한다. 계정 · DB · 호스트 이름은 정규식으로 검사한다. |
| FR-SETUP-06 | 초기 관리자(이메일 필수 · 이름 · 조직)를 ADMIN · 승인 상태로 등록한다. 같은 이메일의 활성 계정이 있으면 ADMIN 으로 올린다. |
| FR-SETUP-07 | 설정 파일을 패스프레이즈(scrypt + AES-256-GCM, 권한 0600)로 암호화해 원자적으로 쓴다. 패스프레이즈는 폼 입력 또는 `HARBINGER_CONFIG_PASSPHRASE`, 8자 이상. |
| FR-SETUP-08 | 기존 마스터 키가 있는 DB 에 다른 패스프레이즈로 설치하는 것을 거부한다(마스터 키 복호화 검증). |
| FR-SETUP-09 | Setup 이 끝나면 프로세스를 종료한다. 재실행(또는 supervisor 재시작) 시 정상 모드로 기동한다. |
| FR-SETUP-10 | 정상 기동 시 마스터 키가 없으면 만들어 패스프레이즈로 감싸(`lpp:v1`) `system_settings.encryption_key` 에 저장하고, 있으면 풀어서 쓴다. 패스프레이즈가 다르면 기동을 거부한다. |

### 2.2 인증 · 계정 (AUTH)

| ID | 요구사항 |
|----|----------|
| FR-AUTH-01 | 이메일 · 이름 · 조직으로 회원가입한다. `HARBINGER_SIGNUP_SLACK_VERIFY=true`(기본)면 시스템 봇(`slackbot_config.id=1`)으로 Slack 워크스페이스에 이메일이 있는지 확인하고 통과 시 즉시 승인한다. `false` 면 Slack 조회 없이 관리자 승인 대기로 가입한다. |
| FR-AUTH-02 | 로그인은 이메일 + TOTP 2단계다. 첫 로그인은 QR 로 OTP 를 등록하고, 이후 6자리 코드로 인증한다(±30초 허용). |
| FR-AUTH-03 | 승인 대기 · 비활성 · 삭제 계정은 로그인할 수 없다. |
| FR-AUTH-04 | 세션은 메타DB `fiber_sessions` 에 저장하고 30분 idle 시 만료한다. 활동 중 자동 연장되며, 만료 5분 전 경고 후 [세션 연장](`POST /auth/extend`)할 수 있다. |
| FR-AUTH-05 | 비활성화된 계정의 기존 세션은 60초 주기 재검증으로 파기한다. |
| FR-AUTH-06 | 모든 상태 변경 요청은 CSRF 토큰을 검증한다. 세션 · CSRF 쿠키는 `HttpOnly`(CSRF 제외) · `SameSite=Lax`, `HARBINGER_ENV=prod` 에서 `Secure`. |
| FR-AUTH-07 | 사용자별 라이트/다크 테마를 DB(`users.theme_pref`)에 저장한다. |

### 2.3 사용자 관리 (ADMIN)

| ID | 요구사항 |
|----|----------|
| FR-ADMIN-01 | 관리자는 승인 대기 사용자를 승인한다. |
| FR-ADMIN-02 | 관리자는 다른 사용자의 권한을 ADMIN / USERS 로 바꾼다. 본인 계정은 조작할 수 없다(마지막 관리자 잠김 방지). |
| FR-ADMIN-03 | 관리자는 계정을 비활성화 · 재활성화한다. 비활성 계정이 만든 공지는 계속 발송된다. |
| FR-ADMIN-04 | 비활성 계정만 삭제할 수 있고, 삭제는 행을 지우지 않는 익명화다(이름 · 이메일 · OTP · 조직 제거, `id` 유지). 원래 이메일로 재가입할 수 있다. |

### 2.4 Slack 봇 (BOT)

| ID | 요구사항 |
|----|----------|
| FR-BOT-01 | 봇 이름 · 토큰(`xoxb-`)을 등록 · 수정 · 삭제한다. 수정 시 토큰을 비우면 기존 값을 유지하고, 화면에 토큰을 다시 보여주지 않는다. |
| FR-BOT-02 | 봇 토큰은 마스터 키로 AES-256-GCM 암호화해 저장한다(`enc:v1:`). 평문으로 남은 값은 기동 시 암호화해 다시 저장한다. |
| FR-BOT-03 | `id=1` 봇은 시스템 봇으로, 회원가입 Slack 이메일 검증에 쓴다. |

### 2.5 채널 · 채널 그룹 (CH)

| ID | 요구사항 |
|----|----------|
| FR-CH-01 | 개별 채널(이름 · Slack 채널 ID)을 등록 · 수정 · 삭제한다. 이름 · ID 는 각각 유일하다. |
| FR-CH-02 | 채널 그룹(이름 · 설명)을 등록 · 수정 · 삭제하고, 그룹에 채널을 N:M 으로 매핑한다. |
| FR-CH-03 | 공지 작성 화면에서 그룹을 고르면 소속 채널 정보를 부분 갱신(HTMX)으로 보여준다. |

### 2.6 템플릿 (TPL)

| ID | 요구사항 |
|----|----------|
| FR-TPL-01 | Slack Block Kit JSON 템플릿을 등록 · 수정 · 삭제한다. 본문에 `<title>` · `<content>` · `<refer>` 같은 변수 자리를 둔다. |
| FR-TPL-02 | 템플릿 · 공지 작성 · 이력 화면에서 Slack 모습을 근사한 라이브 미리보기를 보여준다. JSON 검증 · 정렬 버튼을 둔다. |

### 2.7 공지 (NTC)

| ID | 요구사항 |
|----|----------|
| FR-NTC-01 | 공지를 등록 · 수정 · 삭제한다 — 제목 · 메시지 유형(ATTACHMENT=Block Kit 템플릿 / PLAIN=텍스트) · 템플릿 · 채널 그룹 · 봇 · 시작일 · 종료일 · 발송 시각 · 발송 간격(일) · `@here` · `@channel` · 본문 변수(Markdown 편집기). |
| FR-NTC-02 | 발송일은 시작일부터 간격(일)마다이며, 작성 화면에서 예정 발송일을 미리 계산해 보여준다. |
| FR-NTC-03 | 본문의 Markdown 목록(`-` `*` `+`)을 Slack 글머리표로 바꾸고, 변수 값을 JSON 이스케이프해 템플릿에 넣는다. |
| FR-NTC-04 | 작성자 본인 Slack DM 으로 실제와 같은 메시지를 테스트 발송한다. |
| FR-NTC-05 | 목록은 진행 중 / 종료로 나누고 채널 그룹 · 제목 · 내 공지만 필터를 제공한다. 진행 여부는 서비스 기준 타임존(`HARBINGER_TIMEZONE`)의 오늘로 판단한다. |

### 2.8 발송 · 이력 (SEND)

| ID | 요구사항 |
|----|----------|
| FR-SEND-01 | 스케줄러가 매분 0초에 오늘이 기간 안 · 발송 시각(시:분) 일치 · 간격 일치 · 같은 분 이력 없음인 공지를 조회한다. 날짜 · 시각은 DB `NOW()` · `CURDATE()` 기준이며, 세션 `time_zone` 을 `HARBINGER_TIMEZONE` 으로 맞춘다. |
| FR-SEND-02 | 인스턴스가 여럿이면 MySQL `GET_LOCK`(분 단위 이름)을 잡은 인스턴스만 발송한다. |
| FR-SEND-03 | 채널마다 발송하고 8초 타임아웃 · 3회 재시도 · 429 `Retry-After` 대기를 한다. 게시됐을 수 있는 실패(시간 초과 · 5xx)는 재시도하지 않는다. `not_in_channel` 이면 공개 채널에 자동 입장 후 1회 재시도한다. |
| FR-SEND-04 | 채널마다 `notice_history` 1행(SUCCESS / FAILED + 에러 메시지 + 발송 내용)을 남긴다. 공지별 이력 화면(작성자 · ADMIN)에서 기간으로 걸러 보고 성공 · 실패 건수를 보여준다. |
| FR-SEND-05 | 대시보드에 진행 중 공지 · 템플릿 수 · 채널 그룹 수를 보여준다. |

### 2.9 권한 (POL)

| ID | 요구사항 |
|----|----------|
| FR-POL-01 | 공지 · 봇 · 템플릿 · 채널 그룹은 ADMIN 또는 만든 사람만 수정 · 삭제한다. USERS 는 자기 공지만 목록에서 본다. |
| FR-POL-02 | `/admin/*` 는 ADMIN 만 접근한다. |

---

## 3. 기술 스택

| 영역 | 사용 |
|---|---|
| 언어 | Go 1.25 |
| 웹 | [Fiber v2](https://gofiber.io/) · html/template · HTMX · Bootstrap 5 · EasyMDE |
| DB | MySQL 8.x · [`sqlx`](https://github.com/jmoiron/sqlx) |
| 보안 | CSRF(fiber) · TOTP(`pquerna/otp`) · scrypt + AES-256-GCM(설정 파일 · 마스터 키 · 민감 컬럼) |
| 스케줄러 | [`robfig/cron/v3`](https://github.com/robfig/cron) |
| Slack | [`slack-go/slack`](https://github.com/slack-go/slack) |
| 로깅 | logrus |

---

## 4. 디렉터리

```
harbinger/
├── main.go                 # 진입점 — 설정 로드 → Setup 모드 또는 정상 모드(DI · 라우트 · cron · 종료)
├── migrations/             # 0001_init.sql (바이너리 내장, Setup 이 빈 DB 에 실행) + embed.go
├── dev/                    # 로컬 개발용 SQL (meta-grants.sql · sample-data.sql)
├── docs/                   # slack-app-manifest.yaml (Slack App 생성용 매니페스트)
├── internal/
│   ├── setup/              # Setup 위저드 API (토큰 · DB 상태 분류 · 스키마 · 서비스 계정 · 초기 관리자)
│   ├── config/             # 암호화 설정 파일(config.enc.json) 읽기 · 쓰기
│   ├── bootstrap/          # 부팅 설정 로드 · 마스터 키 초기화 · 평문 민감 값 암호화
│   ├── secret/             # 마스터 키 감싸기(lpp:v1) · 데이터 암복호화(enc:v1)
│   ├── database/           # MySQL 연결 풀 (타임아웃 · 세션 time_zone)
│   ├── sessionstore/       # fiber_sessions 세션 저장소 (DDL 없이 DML 만)
│   ├── runtimeenv/         # 환경 변수 (HARBINGER_TIMEZONE · HARBINGER_SIGNUP_SLACK_VERIFY)
│   ├── auth/               # 가입 · 로그인 · OTP · 관리자 · 테마 · 세션 연장
│   ├── notice/             # 공지 CRUD · 발송 · 이력 · 발송 잠금
│   ├── channel/ template/ slackbot/ dashboard/
│   ├── scheduler/          # 매분 cron 워커
│   ├── middleware/         # 인증 · 관리자 · 패닉 복구
│   └── policy/ flash/ safegroup/
└── web/
    ├── views/              # html 템플릿 (setup.html 은 Setup 모드 전용 정적 화면)
    └── public/             # css · js · favicon
```

각 도메인 패키지는 `*_handler.go`(HTTP) · `*_service.go`(로직 · 권한) · `*_store.go`(DB) · `*_model.go` · `routes.go` 로 나뉩니다.

---

## 5. 개발 환경 구성

### 5.1 준비물

- Go 1.25+
- MySQL 8.x (로컬 설치, 예: `brew install mysql@8.0`) — root 계정을 Setup 의 설치 계정으로 씁니다
- (선택) Slack 워크스페이스 + 봇 토큰 — 없어도 화면 · 등록 · 스케줄러 · 실패 이력까지 확인할 수 있습니다

### 5.2 로컬 개발 환경 (기준)

AWS · Slack 없이 내 PC 에서 소스를 직접 실행합니다.

```bash
# 1) 빌드 · 테스트
go mod tidy
go vet ./... && go test ./...

# 2) 첫 실행 — 설정 파일이 없으면 Setup 모드, 로그에 setup_token 출력
HARBINGER_SIGNUP_SLACK_VERIFY=false go run . -port 4000
# 브라우저: http://localhost:4000/setup?setup_token=<로그의 토큰>
```

Setup 입력값(로컬 예):

| 항목 | 값 |
|---|---|
| Host / Port / Database | `127.0.0.1` / `3306` / `harbinger` |
| 서비스 계정 | `harbinger` / `harbinger` |
| 설치 계정 | `root` / (로컬 root 비밀번호) |
| 서비스 계정 생성 | 체크 (호스트 `%`) |
| 초기 관리자 | 내 이메일 |
| 패스프레이즈 | 8자 이상 (예: `dev-passphrase`) |

```bash
# 3) Setup 이 끝나면 프로세스가 종료됩니다 — 패스프레이즈를 넣고 다시 실행
export HARBINGER_CONFIG_PASSPHRASE=dev-passphrase
HARBINGER_SIGNUP_SLACK_VERIFY=false go run . -port 4000

# 4) (선택) 샘플 데이터 — 시스템 봇(가짜 토큰) · 템플릿 · 채널 2개 · 그룹 · 7일 공지
mysql -h 127.0.0.1 -u root -p harbinger < dev/sample-data.sql
# 다음 기동 때 가짜 봇 토큰이 자동으로 암호화됩니다.
```

- 로그인: 초기 관리자 이메일 입력 → OTP 등록(QR, Google Authenticator 등) → 대시보드
- 가입 테스트: `HARBINGER_SIGNUP_SLACK_VERIFY=false` 면 가입 → 승인 대기 → 관리자가 [사용자 관리]에서 승인
- 발송: 가짜 토큰이면 `notice_history` 에 FAILED(`invalid_auth`)로 남습니다. 실제 발송은 [Slack 봇]에서 진짜 토큰으로 바꾸고 채널 ID 를 실제 값으로 바꾸세요.
- 처음부터 다시: `rm data/config.enc.json` 후 `DROP DATABASE harbinger;`
- 템플릿 수정을 바로 보려면 `main.go` 의 `engine.Reload(true)` 주석을 해제합니다. CSS/JS 수정 시 `layout.html` 의 `?v=N` 을 올립니다.

### 5.3 Docker 로 띄울 때 (선택)

```bash
HARBINGER_CONFIG_PASSPHRASE=dev-passphrase docker compose -f docker-compose.dev.yml up -d --build
docker compose -f docker-compose.dev.yml logs harbinger   # setup_token 확인
# http://localhost:4000/setup?setup_token=<토큰>
# Setup: host=meta-db db=harbinger 서비스 계정 harbinger/harbinger · 설치 계정 root/root · 서비스 계정 생성 체크
```

Setup 이 끝나면 컨테이너가 종료되고 restart 정책으로 정상 모드로 다시 뜹니다. 초기화는 `down -v`.

### 5.4 이미지 · CI

- `Dockerfile` — 멀티 스테이지(공개 `golang:1.25-alpine` → `alpine:3.22`), 비루트 사용자, `tzdata` 포함. 사내 미러는 `--build-arg GO_IMAGE=... RUNTIME_IMAGE=...`
- 런타임 이미지에 `web/views` · `web/public` 을 복사합니다(템플릿은 파일에서 읽음). 설정 파일은 `/app/data` 볼륨.
- `.github/workflows/ci.yml` — PR/푸시마다 `go vet` · `go test`, main · 태그 푸시 때 GHCR(`ghcr.io/<owner>/harbinger`)에 이미지 푸시

---

## 6. 배포 설정

### 6.1 실행 옵션 · 환경 변수

| 이름 | 의미 | 기본 |
|---|---|---|
| `-port` | HTTP 포트 | `4000` |
| `-config-file` / `HARBINGER_CONFIG_FILE` | 암호화 설정 파일 경로 | `./data/config.enc.json` |
| `HARBINGER_CONFIG_PASSPHRASE` | 설정 파일 · 마스터 키 패스프레이즈 (정상 모드 필수) | — |
| `HARBINGER_ENV` | `prod`/`production` 이면 세션 · CSRF 쿠키 `Secure` | (dev) |
| `HARBINGER_TIMEZONE` | 서비스 기준 타임존(IANA). 발송 시각 · 오늘 판단 · DB 세션 `time_zone` | `Asia/Seoul` |
| `HARBINGER_SIGNUP_SLACK_VERIFY` | 가입 시 Slack 이메일 검증 | `true` |
| `TZ` | 컨테이너 로그 시각 (이미지 기본 `Asia/Seoul`) | — |

작업 디렉터리에 `web/views` · `web/public` 이 있어야 합니다(이미지는 `/app`).

### 6.2 메타DB · 설치

| 테이블 | 역할 |
|---|---|
| `users` | 계정 (OTP 비밀키 `otp_code` 는 암호화 저장) |
| `slackbot_config` | Slack 봇 (토큰 암호화 저장, id=1 = 시스템 봇) |
| `templates` | Block Kit 템플릿 |
| `channel_details` · `channel_groups` · `channel_group_mapping` | 채널 · 그룹 · N:M 매핑 |
| `notice_schedules` | 공지 스케줄 (스케줄러가 매분 조회) |
| `notice_history` | 채널 단위 발송 이력 |
| `fiber_sessions` | 세션 저장소 |
| `system_settings` | 시스템 설정 — `encryption_key`(패스프레이즈로 감싼 마스터 키) |

- 계정: 서비스 계정 `SELECT, INSERT, UPDATE, DELETE ON harbinger.*` · 설치 계정(설치 때만) `CREATE` 등 DDL + `CREATE USER` · `GRANT OPTION`
- DDL 권한을 줄 수 없는 조직: DBA 가 `migrations/0001_init.sql` 을 먼저 반영하고 서비스 계정을 만든 뒤, Setup 에서 설치 계정을 비우고 진행합니다.
- 문자셋 `utf8mb4` / `utf8mb4_general_ci`. 세션 `time_zone` 은 앱이 맞추므로 DB 서버 타임존(RDS 기본 UTC 등)은 바꾸지 않아도 됩니다.
- **패스프레이즈를 잃으면 설정 파일도 봇 토큰 · OTP 도 복구할 수 없습니다.** 설정 파일만 잃었다면 같은 패스프레이즈로 Setup 을 다시 하면 됩니다(마스터 키는 DB 에 있음).

### 6.3 네트워크

| 방향 | 대상 | 포트 |
|---|---|---|
| 인바운드 | 사용자 브라우저 → Harbinger | 4000 (앞단 LB/프록시 권장, HTTPS 종료 후 `HARBINGER_ENV=prod`) |
| 아웃바운드 | Harbinger → 메타DB | 3306 |
| 아웃바운드 | Harbinger → `slack.com` (Slack Web API) | 443 |

AWS IAM 권한은 필요 없습니다.

### 6.4 Slack App

[`docs/slack-app-manifest.yaml`](docs/slack-app-manifest.yaml) 로 앱을 만들면 아래 scope 가 미리 들어갑니다.
api.slack.com/apps → Create New App → **From an app manifest** → 파일 내용 붙여넣기 → Install to Workspace → Bot User OAuth Token(`xoxb-`)을 [봇 관리]에 등록.

봇 토큰(`xoxb-`)에 필요한 Bot Token Scopes:

| Scope | 쓰는 곳 |
|---|---|
| `chat:write` | 채널 발송 · DM 테스트 발송 |
| `channels:join` | `not_in_channel` 시 공개 채널 자동 입장 |
| `im:write` | 테스트 발송 DM 열기 |
| `users:read` · `users:read.email` | 가입 Slack 이메일 검증 · 테스트 발송 대상 조회 |

비공개 채널은 봇을 채널에 직접 초대해야 합니다.

---

## 7. 다른 조직에 설치할 때 바꿀 것

| 항목 | 위치 | 방법 |
|---|---|---|
| 메타DB · 계정 | Setup 위저드 | 설치 시 입력 (코드 수정 없음) |
| 타임존 | `HARBINGER_TIMEZONE` | 환경 변수 |
| Slack 가입 검증 | `HARBINGER_SIGNUP_SLACK_VERIFY` | Slack 미사용 · 다른 워크스페이스 정책이면 `false` |
| 이미지 레지스트리 | `Dockerfile` ARG · `ci.yml` | `--build-arg` 또는 워크플로 수정 |
| 로그인 화면 이메일 예시 | `web/views/login.html` placeholder (`you@example.com`) | 조직 도메인으로 수정(선택) |

---

## 8. 알려진 제약

- 메시지 템플릿 변수는 `<키>` 문자열 치환이라 템플릿 JSON 안의 같은 문자열도 바뀝니다.
- `notice_history.send_channel_ids` 는 이전 버전 호환 컬럼입니다(안정화 후 DROP 가능).
- 세션 · CSRF 쿠키 `Secure` 는 `HARBINGER_ENV` 로만 정합니다(HTTPS 앞단 필수).
- 봇 토큰 컬럼은 `varchar(300)` 이라 암호문 기준 약 190자 이하 토큰만 저장됩니다(일반 `xoxb-` 토큰은 60자 안팎).

## 9. 보안 메모

- 설정 파일: scrypt(N=2^15) + AES-256-GCM, `instance_id` 를 솔트 · AAD 로 사용, 0600 권한 검사
- 마스터 키: `system_settings.encryption_key = lpp:v1:<salt>:<암호문>` — DB 덤프만으로는 풀 수 없음
- 민감 컬럼: `enc:v1:<base64(nonce+ciphertext)>`, 접두어 없는 값은 이관 전 평문으로 읽고 기동 시 암호화
- Setup 토큰 상수시간 비교, 설치 계정 미저장, 식별자 정규식 검사, 서비스 계정 DML 전용

---

## License

Apache License 2.0 — [LICENSE](LICENSE)
