# Harbinger

> Slack 채널 그룹 · Block Kit 템플릿을 묶어 정해진 날짜 · 시각에 공지를 자동 발송하는 공지 스케줄러.

단일 바이너리 Go 서비스(Fiber + MySQL)입니다. 외부 의존은 **MySQL 메타DB** 와 **Slack API** 뿐이며 AWS 등 클라우드 의존이 없습니다.
첫 실행은 **설치(Setup) 위저드**로 시작합니다 — 패스프레이즈로 DB 접속 정보를 암호화 저장하고, 빈 DB 면 스키마를 만듭니다.

---

## 1. 핵심 흐름

1. **설치** — 설정 파일이 없으면 Setup 모드로 기동 → 1회용 토큰으로 `/setup` 접속 → 메타DB(TLS) · 서비스 계정 · 설치 계정 · 초기 관리자 · 패스프레이즈 · 운영 설정 초기값 입력 → DB · 스키마 · 서비스 계정 생성 → 관리자 OTP 등록 → `./data/config.enc.json` 작성 → **재시작 없이** 정상 모드로 전환
2. **정상 기동(재시작 시)** — 환경변수 `HARBINGER_CONFIG_PASSPHRASE` 로 설정 파일 복호화 → 메타DB 연결 → 스키마 버전 확인 → 데이터 암호화 마스터 키 준비 → 운영 설정(`system_settings`) 적용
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
| FR-SETUP-04 | 설치 계정으로 DB 가 없으면 만들고, 빈 DB 면 바이너리에 내장한 스키마(`migrations/0001_init.sql`)를 생성한다. 이전 버전 Harbinger DB 면 없는 테이블만 보충하고, 컬럼이 다르면 기동 · 설치를 거부한다(배포 전이라 스키마 변경은 `0001_init.sql` 에 직접 반영 — 별도 ALTER 파일 없음). |
| FR-SETUP-05 | 선택 시 설치 계정으로 서비스 계정을 만들고(`CREATE USER IF NOT EXISTS`) 메타DB 에 `SELECT · INSERT · UPDATE · DELETE` 만 부여한다. 계정 · DB · 호스트 이름은 정규식으로 검사한다. |
| FR-SETUP-06 | 초기 관리자(이메일 필수 · 이름 · 조직)를 ADMIN · 승인 상태로 등록한다. 같은 이메일의 활성 계정이 있으면 ADMIN 으로 올리고 잠금을 푼다. 위저드 마지막 단계에서 관리자 OTP 를 QR 로 등록하고 코드를 확인해야 설치가 끝난다(설치한 사람 = 관리자 본인 확인). |
| FR-SETUP-07 | 설정 파일을 패스프레이즈(scrypt + AES-256-GCM, 파일 0600 · 디렉터리 0700)로 암호화해 원자적으로 쓴다. 패스프레이즈는 첫 설치 때 폼 입력(또는 `HARBINGER_CONFIG_PASSPHRASE`), 8자 이상. |
| FR-SETUP-08 | 기존 마스터 키가 있는 DB 에 다른 패스프레이즈로 설치하는 것을 거부한다(마스터 키 복호화 검증). |
| FR-SETUP-09 | Setup 이 끝나면 Setup 앱을 내리고 같은 프로세스 · 같은 포트로 정상 모드를 시작한다(재시작 없음). 설치 화면은 로그인 화면으로 넘어가고, 이후 `/setup` 은 열리지 않는다. |
| FR-SETUP-10 | 마스터 키가 없으면 만들어 패스프레이즈로 감싸(`lpp:v1`) `system_settings.encryption_key` 에 저장하고, 있으면 풀어서 쓴다. 패스프레이즈가 다르면 기동을 거부한다. |
| FR-SETUP-11 | 위저드에서 메타DB TLS(사용 안 함 · preferred · skip-verify · true)와 운영 설정 초기값(서비스 시간대 · HTTPS 여부 · Slack 본인 확인)을 받는다. TLS 는 설정 파일에, 나머지는 `system_settings` 에 저장한다. |
| FR-SETUP-12 | 정상 기동 시 메타DB 에 이 버전이 쓰는 컬럼 · 테이블이 있는지 확인하고, 없으면 없는 항목을 안내하며 기동을 멈춘다(서비스 계정은 DDL 을 실행하지 않음). |

### 2.2 인증 · 계정 (AUTH)

| ID | 요구사항 |
|----|----------|
| FR-AUTH-01 | 이메일 · 이름 · 조직으로 회원가입한다. 설정 「Slack 본인 확인」이 켜져 있으면(기본) 시스템 봇(`slackbot_config.id=1`)으로 Slack 워크스페이스에 이메일이 있는지 확인하고 통과 시 즉시 승인한다. 꺼져 있으면 Slack 조회 없이 관리자 승인 대기로 가입한다. 이미 가입된 이메일은 거부한다. |
| FR-AUTH-02 | 로그인은 이메일 + TOTP 2단계다. 첫 로그인(또는 관리자 OTP 초기화 후)은 QR 로 OTP 를 등록하고, 이후 6자리 코드로 인증한다(±30초 허용). |
| FR-AUTH-03 | 미등록 · 승인 대기 · 비활성 · 삭제 · 잠긴 계정은 로그인할 수 없고, 화면에는 같은 문구를 보여준다(어떤 이메일이 등록돼 있는지 문구로 구분되지 않게). 사유는 감사 로그에 남긴다. |
| FR-AUTH-08 | OTP 가 없는 계정은 본인 확인 뒤에만 QR 을 발급한다(이메일만으로 OTP 선점 불가). 본인 확인은 관리자가 발급한 1회용 **등록 코드**(FR-ADMIN-05)로 하고, 「Slack 본인 확인」이 켜져 있으면 Slack DM 인증 코드(6자리, 10분, 코드당 5회, 세션에는 해시만)로 대신할 수 있다. 등록 코드가 없고 Slack 도 꺼져 있으면, 관리자가 가입을 승인한 첫 등록만 바로 진행하고, OTP 를 초기화한 계정 · 코드가 만료 · 무효된 계정은 "관리자에게 등록 코드를 요청하세요"로 거부한다. |
| FR-AUTH-09 | OTP · 인증 코드를 연속으로 틀리면(설정 「로그인 연속 실패 허용 횟수」, 기본 5) 계정을 잠근다. 성공하면 횟수를 0 으로 되돌린다. 잠긴 계정은 관리자가 푼다. |
| FR-AUTH-10 | `POST /auth/*` 는 IP 기준 분당 60회로 제한한다(메모리). |
| FR-AUTH-11 | 로그인에 성공하면 세션 ID 를 새로 발급한다(세션 고정 방지). 로그아웃은 `POST /auth/logout` 이고 서버 세션을 지운다. |
| FR-AUTH-04 | 세션은 메타DB `fiber_sessions` 에 저장하고 30분 idle 시 만료한다. 활동 중 자동 연장되며, 만료 5분 전 경고 후 [세션 연장](`POST /auth/extend`)할 수 있다. |
| FR-AUTH-05 | 비활성화된 계정의 기존 세션은 60초 주기 재검증으로 파기한다. |
| FR-AUTH-06 | 모든 상태 변경 요청은 CSRF 토큰을 검증한다. 세션 · CSRF 쿠키는 `HttpOnly`(CSRF 제외) · `SameSite=Lax`, 설정 「HTTPS 사용」이 켜져 있으면 `Secure` + HSTS. |
| FR-AUTH-07 | 사용자별 라이트/다크 테마를 DB(`users.theme_pref`)에 저장한다. |

### 2.3 사용자 관리 (ADMIN)

| ID | 요구사항 |
|----|----------|
| FR-ADMIN-01 | 관리자는 승인 대기 사용자를 승인한다. |
| FR-ADMIN-02 | 관리자는 다른 사용자의 권한을 ADMIN / USERS 로 바꾼다. 본인 계정은 조작할 수 없다(마지막 관리자 잠김 방지). |
| FR-ADMIN-03 | 관리자는 계정을 비활성화 · 재활성화한다. 비활성 계정이 만든 공지는 계속 발송된다. |
| FR-ADMIN-04 | 비활성 계정만 삭제할 수 있고, 삭제는 행을 지우지 않는 익명화다(이름 · 이메일 · OTP · 조직 제거, `id` 유지). 원래 이메일로 재가입할 수 있다. |
| FR-ADMIN-05 | 관리자는 잠긴 계정의 잠금을 풀고(실패 횟수 0), 사용자의 OTP 를 초기화한다(기기 분실 · 교체). OTP 초기화 때와 OTP 미등록 계정에 [등록 코드 발급]으로 1회용 등록 코드를 발급한다 — 대문자 · 숫자 12자(`XXXX-XXXX-XXXX`), 유효 시간 설정(기본 24시간), 연속 실패가 「로그인 연속 실패 허용 횟수」(기본 5회)에 닿으면 무효, 재발급하면 이전 코드 무효, DB 에는 SHA-256 해시만, 비교는 상수 시간, 발급 화면에서 한 번만 보여 준다. 관리자는 별도 채널로 전달한다. 목록에 잠김 · 실패 횟수 · OTP 미등록 · 등록 코드 대기를 표시한다. |
| FR-ADMIN-06 | [설정] 화면(`/admin/settings`)에서 운영 설정을 바꾼다 — 서비스 시간대 · HTTPS · 신뢰 프록시 대역 · 클라이언트 IP 헤더 · Slack 본인 확인 · 로그인 연속 실패 허용 횟수 · 디버그 로그 · 메타DB TLS. 재기동이 필요한 항목은 화면에 표시하고, 나머지는 저장 즉시 적용한다. |
| FR-ADMIN-07 | 로그인 성공 · 실패 · 잠금 · 차단, 로그아웃, OTP 등록(설치 위저드 초기 관리자 포함), 등록 코드 발급 · 재발급 · 사용 · 실패 · 무효(코드 값 제외), Slack 인증 코드 발송 · 사용 · 실패, 가입, 사용자 조작(승인 · 권한 · 활성 · 삭제 · 잠금 해제 · OTP 초기화), 설정 변경, 봇 생성 · 수정(토큰 변경) · 삭제, 설치 완료를 `audit_logs` 에 남긴다(행위자 · IP · 시각, 비밀값 제외). [감사 로그] 화면에서 행위 · 이메일 · 기간으로 조회한다. |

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
| FR-NTC-05 | 목록은 진행 중 / 종료로 나누고 채널 그룹 · 제목 · 내 공지만 필터를 제공한다. 진행 여부는 서비스 시간대(설정 `server_timezone`)의 오늘로 판단한다. |

### 2.8 발송 · 이력 (SEND)

| ID | 요구사항 |
|----|----------|
| FR-SEND-01 | 스케줄러가 매분 0초에 오늘이 기간 안 · 발송 시각(시:분) 일치 · 간격 일치 · 같은 분 이력 없음인 공지를 조회한다. 날짜 · 시각은 DB `NOW()` · `CURDATE()` 기준이며, 세션 `time_zone` 을 서비스 시간대(설정 `server_timezone`)로 맞춘다. |
| FR-SEND-02 | 인스턴스가 여럿이면 MySQL `GET_LOCK`(분 단위 이름)을 잡은 인스턴스만 발송한다. |
| FR-SEND-03 | 채널마다 발송하고 8초 타임아웃 · 3회 재시도 · 429 `Retry-After` 대기를 한다. 게시됐을 수 있는 실패(시간 초과 · 5xx)는 재시도하지 않는다. `not_in_channel` 이면 공개 채널에 자동 입장 후 1회 재시도한다. |
| FR-SEND-04 | 채널마다 `notice_history` 1행(SUCCESS / FAILED + 에러 메시지 + 발송 내용)을 남긴다. 공지별 이력 화면(작성자 · ADMIN)에서 기간으로 걸러 보고 성공 · 실패 건수를 보여준다. |
| FR-SEND-05 | 대시보드에 진행 중 공지 · 템플릿 수 · 채널 그룹 수를 보여준다. |

### 2.9 권한 (POL)

| ID | 요구사항 |
|----|----------|
| FR-POL-01 | 공지 · 봇 · 템플릿 · 채널 그룹은 ADMIN 또는 만든 사람만 수정 · 삭제한다. USERS 는 자기 공지만 목록에서 본다. |
| FR-POL-02 | `/admin/*` 는 ADMIN 만 접근한다. |
| FR-POL-03 | 수정 화면(봇 수정 등)도 저장 API 와 같은 기준(작성자 또는 ADMIN)으로 막는다. |

---

## 3. 기술 스택

| 영역 | 사용 |
|---|---|
| 언어 | Go 1.26 |
| 웹 | [Fiber v3](https://gofiber.io/) · html/template · HTMX |
| UI | Argus CSS Framework 2.0.5(`web/public/vendor`, violet 테마 · 라이트 기본 · 사이드바 레이아웃) · Phosphor 아이콘 · Manrope / Noto Sans KR / JetBrains Mono — 모두 self-host |
| DB | MySQL 8.x · [`sqlx`](https://github.com/jmoiron/sqlx) |
| 보안 | CSRF · limiter(fiber) · CSP nonce · TOTP(`pquerna/otp`) · scrypt + AES-256-GCM(설정 파일 · 마스터 키 · 민감 컬럼) |
| 스케줄러 | [`robfig/cron/v3`](https://github.com/robfig/cron) |
| Slack | [`slack-go/slack`](https://github.com/slack-go/slack) |
| 로깅 | logrus |

---

## 4. 디렉터리

```
harbinger/
├── cmd/harbinger/server.go # 진입점 — 설정 로드 → Setup 모드 또는 정상 모드(DI · 라우트 · cron · 종료)
├── migrations/             # 0001_init.sql (바이너리 내장, 설치 위저드가 실행) + embed.go
├── dev/                    # 로컬 개발용 SQL (meta-grants.sql · sample-data.sql)
├── docs/                   # slack-app-manifest.yaml (Slack App 생성용 매니페스트)
├── internal/
│   ├── setup/              # Setup 위저드 API (토큰 · DB 상태 분류 · 스키마 · 서비스 계정 · 초기 관리자)
│   ├── config/             # 암호화 설정 파일(config.enc.json) 읽기 · 쓰기
│   ├── bootstrap/          # 부팅 설정 로드 · 마스터 키 초기화 · 평문 민감 값 암호화
│   ├── secret/             # 마스터 키 감싸기(lpp:v1) · 데이터 암복호화(enc:v1)
│   ├── database/           # MySQL 연결 풀 (타임아웃 · 세션 time_zone)
│   ├── sessionstore/       # fiber_sessions 세션 저장소 (DDL 없이 DML 만)
│   ├── settings/           # 운영 설정(system_settings) 정의 · 검증 · 저장 · 적용
│   ├── runtimeenv/         # 적용 중인 운영 설정값(시간대 · Slack 본인 확인 · 잠금 임계값)을 패키지 간에 공유
│   ├── audit/              # 감사 로그(audit_logs) 기록 · 조회
│   ├── admin/              # [설정] · [감사 로그] 화면
│   ├── auth/               # 가입 · 로그인 · Slack 본인 확인 · OTP · 잠금 · 관리자 · 테마 · 세션 연장
│   ├── notice/             # 공지 CRUD · 발송 · 이력 · 발송 잠금
│   ├── channel/ template/ slackbot/ dashboard/
│   ├── scheduler/          # 매분 cron 워커
│   ├── middleware/         # 인증 · 관리자 · 패닉 복구 · 오류 응답 · 보안 헤더(CSP)
│   └── policy/ flash/ safegroup/
└── web/
    ├── views/              # html 템플릿 (setup.html 은 Setup 모드 전용 정적 화면)
    └── public/             # vendor(Argus CSS · Phosphor) · fonts · js · favicon
```

각 도메인 패키지는 `*_handler.go`(HTTP) · `*_service.go`(로직 · 권한) · `*_store.go`(DB) · `*_model.go` · `routes.go` 로 나뉩니다.

---

## 5. 개발 환경 구성

### 5.1 준비물

- Go 1.26+
- MySQL 8.x (로컬 설치, 예: `brew install mysql@8.0`) — root 계정을 Setup 의 설치 계정으로 씁니다
- (선택) Slack 워크스페이스 + 봇 토큰 — 없어도 화면 · 등록 · 스케줄러 · 실패 이력까지 확인할 수 있습니다

### 5.2 로컬 개발 환경 (기준)

AWS · Slack 없이 내 PC 에서 소스를 직접 실행합니다.

```bash
# 1) 빌드 · 테스트
go mod tidy
go vet ./... && go test ./...

# 2) 첫 실행 — 설정 파일이 없으면 Setup 모드, 로그에 setup_token 출력 (환경변수 불필요)
go run ./cmd/harbinger -port 4000
# 브라우저: http://localhost:4000/setup?setup_token=<로그의 토큰>
```

Setup 입력값(로컬 예):

| 항목 | 값 |
|---|---|
| Host / Port / Database / TLS | `127.0.0.1` / `3306` / `harbinger` / 사용 안 함 |
| 서비스 계정 | `harbinger` / `harbinger` |
| 설치 계정 | `root` / (로컬 root 비밀번호) |
| 서비스 계정 생성 | 체크 (호스트 `%`) |
| 초기 관리자 | 내 이메일 |
| 패스프레이즈 | 8자 이상 (예: `dev-passphrase`) |
| HTTPS · Slack 본인 확인 | 끔 · 끔 (로컬은 http · Slack 없음) |

마지막 단계에서 관리자 OTP 를 등록하면 같은 프로세스가 정상 모드로 넘어가고 로그인 화면이 열립니다.

```bash
# 3) 다시 띄울 때 — 패스프레이즈를 환경변수로 (명령줄 · 셸 히스토리에 값을 남기지 않음)
read -rs HARBINGER_CONFIG_PASSPHRASE && export HARBINGER_CONFIG_PASSPHRASE
go run ./cmd/harbinger -port 4000

# 4) (선택) 샘플 데이터 — 시스템 봇(가짜 토큰) · 템플릿 · 채널 2개 · 그룹 · 7일 공지
mysql -h 127.0.0.1 -u root -p harbinger < dev/sample-data.sql
# 다음 기동 때 가짜 봇 토큰이 자동으로 암호화됩니다.
```

- 로그인: 초기 관리자 이메일 → OTP 코드 → 대시보드
- 가입 테스트: Slack 본인 확인이 꺼져 있으면 가입 → 승인 대기 → 관리자가 [사용자 관리]에서 승인 → 첫 로그인에 OTP 등록
- 잠금 테스트: OTP 를 5번 틀리면 잠기고, 관리자가 [사용자 관리]에서 [잠금 해제]
- 등록 코드 테스트: [사용자 관리]에서 [OTP 초기화] → 화면에 한 번 나온 코드를 복사 → 그 사용자로 로그인 → 등록 코드 입력 → OTP 재등록
- 발송: 가짜 토큰이면 `notice_history` 에 FAILED(`invalid_auth`)로 남습니다. 실제 발송은 [Slack 봇]에서 진짜 토큰으로 바꾸고 채널 ID 를 실제 값으로 바꾸세요.
- 처음부터 다시: `rm data/config.enc.json` 후 `DROP DATABASE harbinger;`
- 이전 버전으로 만든 로컬 DB 는 스키마가 달라 기동이 멈춥니다 — `rm data/config.enc.json` 후 DB 를 지우고 다시 설치합니다.
- 레포 루트에서 실행합니다(`web/` · `data/` 를 작업 디렉터리 기준으로 읽음). 바이너리는 `go build -o harbinger ./cmd/harbinger`.
- 템플릿 수정을 바로 보려면 `cmd/harbinger/server.go` 의 `html.New(...)` 뒤에 `engine.Reload(true)` 를 넣습니다. CSS/JS 수정 시 `layout.html` 의 `?v=N` 을 올립니다.
- 인라인 `<script>` 는 `nonce="{{.cspNonce}}"` 를 붙여야 실행됩니다(CSP). `onclick=` 같은 인라인 이벤트 속성은 쓰지 않고, 삭제 확인은 `<form data-confirm="문구">` 로 씁니다.

### 5.3 Docker 로 띄울 때 (선택)

```bash
mkdir -p secrets && (umask 077; read -rsp 'passphrase: ' p && printf 'HARBINGER_CONFIG_PASSPHRASE=%s\n' "$p" > secrets/harbinger.env)
docker compose -f docker-compose.dev.yml up -d --build
docker compose -f docker-compose.dev.yml logs harbinger   # setup_token 확인
# http://localhost:4000/setup?setup_token=<토큰>
# Setup: host=meta-db db=harbinger 서비스 계정 harbinger/harbinger · 설치 계정 root/root · 서비스 계정 생성 체크
```

`secrets/` 는 git · 이미지에서 제외됩니다. 초기화는 `down -v`.

### 5.4 이미지 · CI

- `Dockerfile` — 멀티 스테이지(공개 `golang:1.26-alpine` → `alpine:3.22`), 비루트 사용자, `tzdata` 포함. 사내 미러는 `--build-arg GO_IMAGE=... RUNTIME_IMAGE=...`
- 런타임 이미지에 `web/views` · `web/public` 을 복사합니다(템플릿은 파일에서 읽음). 설정 파일은 `/app/data` 볼륨.
- `.github/workflows/ci.yml` — PR/푸시마다 `go vet` · `go test` · `govulncheck`(취약점 있으면 실패) · `gosec`(High), main · 태그 푸시 때 GHCR(`ghcr.io/<owner>/harbinger`)에 이미지 푸시
- `.github/dependabot.yml` — Go 모듈(주간) · GitHub Actions · Docker 베이스 이미지(월간). 올린 뒤 로컬에서 설치 · 로그인 · 공지 발송 확인

---

## 6. 배포 설정

### 6.1 실행 옵션 · 환경변수

| 종류 | 이름 | 의미 | 기본 |
|---|---|---|---|
| 환경변수 | `HARBINGER_CONFIG_PASSPHRASE` | 설정 파일 · 마스터 키 패스프레이즈. 재시작 때 필요(첫 설치는 위저드 폼) | — |
| 플래그 | `-port` | HTTP 포트 | `4000` |
| 플래그 | `-config-file` | 암호화 설정 파일 경로 | `./data/config.enc.json` |

그 밖의 값은 환경변수로 받지 않습니다 — 설치 위저드 초기값 → [설정] 화면(6.5).
작업 디렉터리에 `web/views` · `web/public` 이 있어야 합니다(이미지는 `/app`).

**패스프레이즈 주입** — 실행 구문 · Dockerfile · compose 파일에 값을 적지 않습니다.

- Docker / compose: 0600 권한 env 파일(`secrets/harbinger.env`, git · 이미지 제외)을 `env_file` 로, 또는 Docker secret
- Kubernetes: Secret → `env.valueFrom.secretKeyRef`
- systemd: `EnvironmentFile=/etc/harbinger/harbinger.env`(root 소유 0600)
- 서버는 읽은 뒤 자기 프로세스 환경에서 지웁니다(이후 자식 프로세스로 넘어가지 않음).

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
| `system_settings` | 시스템 설정 — `encryption_key`(패스프레이즈로 감싼 마스터 키) · 운영 설정값 |
| `audit_logs` | 감사 로그(추가 전용) |

- 계정: 서비스 계정 `SELECT, INSERT, UPDATE, DELETE ON harbinger.*` · 설치 계정(설치 때만) `CREATE` 등 DDL + `CREATE USER` · `GRANT OPTION`
- DDL 권한을 줄 수 없는 조직: DBA 가 `migrations/0001_init.sql` 을 먼저 반영하고 서비스 계정을 만든 뒤, Setup 에서 설치 계정을 비우고 진행합니다.
- **스키마 확인**: 서버는 기동 시 이 버전이 쓰는 컬럼 · 테이블이 있는지 확인하고, 없으면 기동을 멈춥니다. 배포 전이라 스키마 변경은 `0001_init.sql` 에 직접 반영하며 별도 ALTER 파일은 두지 않습니다. 배포 후 스키마를 바꾸면 `0002_*.sql` 부터 추가합니다.
- 메타DB TLS: RDS 등 공인 인증서면 `true`, 사설 인증서면 `skip-verify`(암호화만), 혼재 환경이면 `preferred`. [설정] 화면에서 바꾸면 설정 파일을 다시 쓰고 재기동 후 적용됩니다.
- 문자셋 `utf8mb4` / `utf8mb4_general_ci`. 세션 `time_zone` 은 앱이 맞추므로 DB 서버 타임존(RDS 기본 UTC 등)은 바꾸지 않아도 됩니다.
- **패스프레이즈를 잃으면 설정 파일도 봇 토큰 · OTP 도 복구할 수 없습니다.** 설정 파일만 잃었다면 같은 패스프레이즈로 Setup 을 다시 하면 됩니다(마스터 키는 DB 에 있음).

### 6.3 네트워크

| 방향 | 대상 | 포트 |
|---|---|---|
| 인바운드 | 사용자 브라우저 → Harbinger | 4000 (앞단 LB/프록시 권장, HTTPS 종료 후 [설정] 「HTTPS 사용」 · 「신뢰 프록시 대역」) |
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
| `im:write` | 테스트 발송 · 본인 확인 인증 코드 DM 열기 |
| `users:read` · `users:read.email` | 가입 Slack 이메일 검증 · OTP 등록 전 본인 확인 DM 대상 조회 · 테스트 발송 대상 조회 |

비공개 채널은 봇을 채널에 직접 초대해야 합니다.

### 6.5 운영 설정 ([설정] 화면)

| 키 | 항목 | 기본 | 적용 |
|---|---|---|---|
| `server_timezone` | 서비스 시간대(IANA) — 발송 시각 · 오늘 판단 · DB 세션 `time_zone` | `Asia/Seoul` | 재기동 |
| `cookie_secure` | HTTPS 사용 — 세션 · CSRF 쿠키 `Secure` + HSTS | `false` | 재기동 |
| `trusted_proxies` | 신뢰 프록시 IP/CIDR(쉼표). 이 대역에서 온 요청만 IP 헤더를 믿음 | (없음) | 재기동 |
| `proxy_header` | 클라이언트 IP 헤더 | `X-Forwarded-For` | 재기동 |
| `slack_verify` | Slack 본인 확인(가입 자동 승인 · 등록 코드 대신 DM 코드로 본인 확인) | `true` | 즉시 |
| `login_max_failures` | 로그인 연속 실패 허용 횟수(3~20). OTP 등록 코드 실패 한도도 같은 값 | `5` | 즉시 |
| `enroll_code_ttl_hours` | OTP 등록 코드 유효 시간(1~168시간) | `24` | 즉시 |
| `debug_log` | 디버그 로그 | `false` | 즉시 |
| (설정 파일) `db_tls` | 메타DB TLS | 사용 안 함 | 재기동 |

설정 변경은 항목마다 감사 로그에 남습니다. Slack 봇 토큰은 [봇 관리]에서 바꿉니다(암호화 저장, 화면에 다시 보여주지 않음).

---

## 7. 다른 조직에 설치할 때 바꿀 것

| 항목 | 위치 | 방법 |
|---|---|---|
| 메타DB · 계정 · TLS | Setup 위저드 | 설치 시 입력 (코드 수정 없음) |
| 시간대 · HTTPS · Slack 본인 확인 | Setup 위저드 → [설정] 화면 | 설치 시 초기값, 이후 화면에서 변경 |
| 신뢰 프록시 · IP 헤더 | [설정] 화면 | 앞단 LB · 프록시 대역 |
| 패스프레이즈 주입 | 실행 환경 secret | 6.1 참고 |
| 이미지 레지스트리 | `Dockerfile` ARG · `ci.yml` | `--build-arg` 또는 워크플로 수정 |
| 로그인 화면 이메일 예시 | `web/views/login.html` placeholder (`you@example.com`) | 조직 도메인으로 수정(선택) |

---

## 8. 알려진 제약

- 메시지 템플릿 변수는 `<키>` 문자열 치환이라 템플릿 JSON 안의 같은 문자열도 바뀝니다.
- `notice_history.send_channel_ids` 는 이전 버전 호환 컬럼입니다(안정화 후 DROP 가능).
- 봇 토큰 컬럼은 `varchar(300)` 이라 암호문 기준 약 190자 이하 토큰만 저장됩니다(일반 `xoxb-` 토큰은 60자 안팎).
- OTP 코드 재사용(같은 30초 구간 안에서 같은 코드로 다시 로그인)은 막지 않습니다(공통 결정).
- 「Slack 본인 확인」이 켜진 동안 Slack 확인으로 자동 승인된 계정이 OTP 를 등록하기 전에 Slack 을 끄면, 그 계정의 첫 등록은 관리자 승인 계정과 같이 바로 진행됩니다. Slack 을 끄기 전에 OTP 미등록 계정에는 [등록 코드 발급]을 하세요.
- 로그인 문구는 계정 상태와 무관하게 같지만, OTP 를 등록한 활성 계정은 OTP 입력 화면으로 넘어가므로 화면 흐름으로는 활성 계정 여부를 알 수 있습니다(연속 실패 잠금 · 레이트리밋으로 대입 공격을 막음).
- 레이트리밋은 인스턴스 메모리 기준입니다(여러 대로 띄우면 대수만큼 늘어남). 계정 잠금은 DB 기준이라 인스턴스와 무관합니다.
- CSP `style-src` 에 `'unsafe-inline'` 이 있습니다(기존 화면의 style 속성). 스크립트는 nonce 로만 실행됩니다.
- Fiber v3 전환 직후 기존 로그인 세션은 모두 끊깁니다(v3 세션은 `session:<ID>` 키로 저장해 v2 세션 행을 읽지 않음). 한 번 다시 로그인하면 되고, 남은 v2 행은 만료 시각에 GC 가 지웁니다.
- 감사 로그는 자동으로 지우지 않습니다. 보관 기간이 필요하면 DBA 가 `created_at` 기준으로 정리합니다.

## 9. 보안

공통 보안 점검 항목 기준 결과입니다(상세 · 커밋은 Notion 「보안 점검」).

| 항목 | 상태 | 조치 |
|---|---|---|
| 로그인 OTP · 첫 OTP 등록 본인 확인 | 조치 | 관리자는 설치 위저드에서 OTP 등록, 사용자는 관리자 발급 1회용 등록 코드(해시 저장 · 상수 시간 비교 · 만료 · 실패 횟수 무효) 또는 Slack DM 인증 코드 확인 후 등록, 셀프 가입은 관리자 승인 |
| 연속 실패 잠금 · 인증 레이트리밋 | 조치 | `users.login_fail_count` · `locked_yn`(설정 임계값, 관리자 해제) + `POST /auth/*` IP 기준 분당 60회 |
| 세션 쿠키 · 세션 고정 · 로그아웃 | 조치 | HttpOnly · SameSite=Lax · Secure(설정), 로그인 성공 시 세션 ID 재발급, `POST /auth/logout` 서버 세션 삭제 |
| 토큰 · 코드 상수 시간 비교 | 양호 | Setup 토큰 · Slack 인증 코드 해시 `crypto/subtle` |
| 서버 권한 검사 · IDOR | 조치 | 모든 API 서버 검사(policy), 봇 수정 화면도 작성자 · ADMIN 검사 |
| 상태 변경 GET 금지 · CSRF | 조치 | 로그아웃 POST 전환, 전역 CSRF 토큰 + SameSite |
| SQL 바인딩 · 식별자 검사 | 양호 | sqlx 바인딩, 설치 시 DB · 계정 · 호스트 정규식 |
| HTML 이스케이프 | 양호 | html/template, Slack 미리보기 이스케이프 |
| 파일 경로 · 다운로드 | 해당 없음 | 사용자 입력 경로 · 다운로드 기능 없음 |
| 요청 본문 크기 | 조치 | 1 MiB(Setup 64 KiB) |
| 보안 헤더 | 조치 | CSP(self + 요청별 nonce, 인라인 이벤트 속성 제거, Argus CSS · Phosphor · 폰트 self-host, 외부 CDN 없음) · nosniff · X-Frame-Options DENY · frame-ancestors 'none' · Referrer-Policy same-origin · HTTPS 면 HSTS |
| 1회성 비밀값 응답 캐시 | 조치 | 정적 자원 외 모든 응답 `Cache-Control: no-store`(설치 QR · 등록 코드 화면 포함) |
| 오류 응답 내부 정보 | 조치 | 전역 오류 응답을 상태별 일반 문구로, 가입 DB 오류 문구 숨김. 공지 · 채널 · 템플릿 · 봇 화면의 실패 안내는 `httperror.SafeMessage` 로 DB · 네트워크 오류를 일반 문구로 바꾸고 상세는 로그에만(관리자 화면은 원문 유지, Harpoon 과 같은 기준) |
| 비밀값 로그 · 응답 | 양호 | 토큰 · OTP · 패스프레이즈 미기록, 봇 토큰 화면 마스킹 |
| 설정 파일 0600 · 데이터 디렉터리 0700 | 조치 | 둘 다 기동 시 검사, 넓으면 거부 |
| 감사 로그 | 조치 | `audit_logs` + [감사 로그] 화면 |
| Setup 토큰 · 설치 후 엔드포인트 닫기 | 양호 | 1회용 토큰, 설치 후 Setup 앱 종료 |
| 메타DB TLS | 조치 | 위저드 · [설정]에서 선택 |
| 컨테이너 | 양호 | non-root(uid 10001) · alpine · `.dockerignore` 로 설정 · secrets 제외 |
| 클라우드 권한 | 해당 없음 | AWS 미사용 |
| CI 점검 · Dependabot · SECURITY.md | 조치 | govulncheck(실패 조건) · gosec · dependabot.yml · [SECURITY.md](SECURITY.md) |
| 의존성 취약점 | 조치 | Fiber v3(v3.7.0) · template/html v3.1.1 · gofiber/utils/v2 로 전환(v2 deprecated 해소), x/crypto v0.59.0(Go 1.26), Dockerfile `golang:1.26-alpine`. fasthttp · klauspost/compress 는 `go mod tidy` 결과를 govulncheck 로 확인 |
| 관리자 입력 외부 URL | 해당 없음 | OAuth · Webhook 등 관리자가 넣는 URL 설정이 없음 |

암호화 방식:

- 설정 파일: scrypt(N=2^15) + AES-256-GCM, `instance_id` 를 솔트 · AAD 로 사용
- 마스터 키: `system_settings.encryption_key = lpp:v1:<salt>:<암호문>` — DB 덤프만으로는 풀 수 없음
- 민감 컬럼: `enc:v1:<base64(nonce+ciphertext)>`, 접두어 없는 값은 이관 전 평문으로 읽고 기동 시 암호화

---

## License

Apache License 2.0 — [LICENSE](LICENSE)
