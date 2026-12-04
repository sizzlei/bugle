# Bugle

> Slack 채널 그룹과 Block Kit 템플릿을 묶어, 정해진 날짜 · 시각에 공지를 자동으로 보내는 공지 스케줄러

[![CI](https://github.com/sizzlei/bugle/actions/workflows/ci.yml/badge.svg)](https://github.com/sizzlei/bugle/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![MySQL](https://img.shields.io/badge/MySQL-8.0%2B-4479A1?logo=mysql&logoColor=white)

**소개 페이지: <https://sizzlei.github.io/bugle/>**

![Bugle 대시보드](docs/images/dashboard.webp)

단일 바이너리 Go 서비스입니다. 필요한 것은 **MySQL 메타DB** 와 **Slack 봇 토큰** 뿐이고, 클라우드 의존이 없습니다. 첫 실행은 설치 위저드로 시작하고, 관리자 OTP 를 등록하면 재시작 없이 바로 서비스가 열립니다.

| 누가 | 어디로 | 어떤 모양 | 언제 | 결과 |
|---|---|---|---|---|
| **Slack 봇**<br>xoxb 토큰, 암호화 저장 | **채널 그룹**<br>채널을 N:M 으로 묶음 | **템플릿**<br>Block Kit JSON | **공지**<br>기간 · 시각 · 간격(일) | **발송 이력**<br>채널마다 성공 · 실패 |

이 문서는 사용 · 운영 가이드입니다. 스크린샷의 이름 · 이메일 · 채널은 모두 예시 데이터입니다.

**목차**

1. [빠른 시작](#1-빠른-시작)
2. [사용자 가이드](#2-사용자-가이드) — [로그인](#21-가입과-로그인) · [전체 흐름](#22-공지-하나-보내기--전체-흐름) · [봇](#23-봇) · [채널](#24-채널과-채널-그룹) · [템플릿](#25-템플릿) · [공지 등록](#26-공지-등록) · [종료 · 재사용](#27-종료된-공지--재사용) · [발송 이력](#28-발송-이력)
3. [관리자 가이드](#3-관리자-가이드) — [권한](#31-권한) · [사용자 관리](#32-사용자-관리) · [등록 코드](#33-otp-등록-코드) · [설정](#34-설정) · [감사 로그](#35-감사-로그) · [문제 해결](#36-문제-해결)
4. [설치와 운영](#4-설치와-운영) — [설치 위저드](#41-설치-위저드) · [패스프레이즈](#42-실행-옵션--패스프레이즈) · [운영 설정](#43-운영-설정) · [메타DB](#44-메타db) · [네트워크](#45-네트워크) · [Slack App](#46-slack-app) · [업그레이드](#47-업그레이드)
5. [개발](#5-개발)
6. [보안](#6-보안)
7. [알려진 제약](#7-알려진-제약)

---

## 1. 빠른 시작

### Docker

MySQL 8.0+ 이 하나 있어야 합니다. 설치 계정(DDL)을 주면 DB · 스키마 · 서비스 계정을 위저드가 만듭니다.

```bash
docker run -d --name bugle -p 4000:4000 -v bugle-data:/app/data ghcr.io/sizzlei/bugle:latest
docker logs bugle        # 1회용 setup_token 이 찍힙니다
# 브라우저: http://localhost:4000/setup?setup_token=<토큰>
```

위저드 네 단계(메타DB → 관리자 · 보안 → 확인 → 관리자 OTP)를 마치면 같은 프로세스가 정상 모드로 넘어가고 로그인 화면이 열립니다. **재시작부터는 패스프레이즈가 필요합니다** — [4.2](#42-실행-옵션--패스프레이즈) 처럼 secret 으로 넣습니다.

```bash
mkdir -p secrets && (umask 077; read -rsp 'passphrase: ' p && printf 'BUGLE_CONFIG_PASSPHRASE=%s\n' "$p" > secrets/bugle.env)
docker rm -f bugle
docker run -d --name bugle -p 4000:4000 -v bugle-data:/app/data --env-file secrets/bugle.env ghcr.io/sizzlei/bugle:latest
```

### 소스에서

```bash
git clone https://github.com/sizzlei/bugle.git && cd bugle
go run ./cmd/bugle -port 4000   # 로그의 setup_token 으로 /setup 접속
```

로그인 후 순서: [봇 관리]에 봇 토큰 등록(처음 등록한 봇이 시스템 봇) → [설정] 확인 → 채널 · 채널 그룹 · 템플릿 → 공지 등록 → [테스트 발송]으로 DM 확인. 화면별 사용법은 [2. 사용자 가이드](#2-사용자-가이드)부터 봅니다.

---

## 2. 사용자 가이드

공지를 등록하는 사용자(USERS)용입니다. 자기가 만든 봇 · 채널 그룹 · 템플릿 · 공지만 고치고 지울 수 있습니다.

### 2.1 가입과 로그인

**가입** — 로그인 화면의 「아직 계정이 없으신가요?」에서 이름 · 이메일 · 조직을 입력합니다. 관리자가 「Slack 본인 확인」을 켜 두었다면 Slack 프로필 이메일과 같은 이메일이 확인되는 즉시 가입됩니다. 꺼져 있으면 「가입 신청 완료」가 뜨고 관리자 승인을 기다립니다.

**첫 로그인 — OTP 등록**

1. 이메일을 입력합니다.
2. 본인 확인을 묻는 화면이 나오면 관리자에게 받은 등록 코드(`XXXX-XXXX-XXXX`)를 넣습니다. Slack 이 연동돼 있으면 Slack DM 으로 받은 6자리 코드로 대신할 수 있습니다.
3. QR 을 Google Authenticator 같은 OTP 앱으로 스캔하고 6자리 코드를 입력합니다.

다음부터는 이메일 → OTP 코드만 넣습니다.

| 로그인 | 2단계 인증 |
|---|---|
| ![로그인](docs/images/login.webp) | ![2단계 인증](docs/images/verify-otp.webp) |

- 60분(관리자 설정) 동안 아무것도 하지 않으면 로그아웃됩니다. 화면을 쓰는 동안에는 자동으로 연장되고, 만료 5분 전에 [세션 연장]을 물어봅니다.
- 오래(기본 90일) 로그인하지 않으면 계정이 잠깁니다. 관리자가 풀어야 합니다.
- OTP 앱을 잃었다면 관리자에게 OTP 초기화를 요청합니다. 별도 채널로 받은 등록 코드로 위 2~3단계를 다시 합니다.
- OTP 를 연속으로 틀리면(기본 5번) 계정이 잠깁니다. 관리자가 풀어야 합니다.
- 「로그인할 수 없습니다」는 이메일이 틀렸거나 승인 대기 · 비활성 · 잠긴 계정입니다. 관리자에게 문의하세요.
- 상단 바의 해 · 달 아이콘으로 라이트 / 다크 테마를 바꿉니다. 선택은 계정에 저장됩니다.

### 2.2 공지 하나 보내기 — 전체 흐름

1. **[봇 관리]** 보낼 봇이 있는지 확인합니다. 없으면 등록합니다.
2. **[채널 관리]** 보낼 채널을 등록하고 채널 그룹에 묶습니다.
3. **[템플릿 관리]** 메시지 모양(Block Kit) 템플릿을 고르거나 만듭니다.
4. **[공지 관리]** 공지를 등록하고 [테스트 발송 (DM)]으로 내 DM 에서 모양을 확인합니다.
5. **[이력]** 보낸 뒤 채널별 성공 · 실패를 봅니다.

대시보드는 오늘 무엇이 몇 시에 나가는지를 먼저 보여 줍니다. 「오늘의 발송」은 진행 중 공지를 발송 시각 순으로, 「그룹별 공지」는 채널 그룹별 분포를, 「운영 상태」는 스케줄러 · 메타DB 연결을 보여 줍니다. 상단 검색창에 공지 제목을 넣고 Enter 를 누르면 공지 목록에서 찾습니다.

### 2.3 봇

![Slack 봇 관리](docs/images/bots.webp)

- 봇 이름과 Bot User OAuth Token(`xoxb-…`)을 등록합니다. 토큰은 암호화해 저장하고 화면에 다시 보여 주지 않습니다.
- 수정할 때 토큰 칸을 비우면 기존 토큰을 그대로 씁니다.
- 처음 등록한 봇(목록의 **시스템** 표시)은 가입 이메일 확인 · 본인 확인 DM 에 쓰입니다.
- 비공개 채널로 보내려면 Slack 에서 그 채널에 봇을 초대해야 합니다. 공개 채널은 첫 발송 때 봇이 알아서 들어갑니다.

### 2.4 채널과 채널 그룹

공지는 채널이 아니라 **채널 그룹**으로 보냅니다.

![채널 관리](docs/images/channels.webp)

| 항목 | 하는 일 |
|---|---|
| 개별 채널 | [새 채널 등록] — 화면에 보일 이름 + Slack 채널 ID. ID 는 Slack 에서 채널 이름을 눌러 맨 아래 「채널 ID」(C 로 시작)를 복사합니다 |
| 채널 그룹 | [새 그룹 생성] 후 그룹 행의 [매핑] → 오른쪽 「채널 매핑」에서 채널을 체크하고 [매핑 저장] |

같은 채널을 여러 그룹에 넣을 수 있습니다. 채널 이름과 ID 는 각각 전체에서 하나뿐이어야 합니다.

### 2.5 템플릿

템플릿은 Slack Block Kit 블록 배열입니다. [Block Kit Builder](https://app.slack.com/block-kit-builder)에서 만든 blocks 를 그대로 붙여 넣어도 됩니다. 본문에 `<title>` · `<content>` · `<refer>` 를 두면 공지마다 그 자리가 바뀝니다.

```json
[
  {"type": "header", "text": {"type": "plain_text", "text": "<title>"}},
  {"type": "section", "text": {"type": "mrkdwn", "text": "<content>"}},
  {"type": "divider"},
  {"type": "context", "elements": [{"type": "mrkdwn", "text": "문의 <refer>"}]}
]
```

![템플릿 편집](docs/images/template-edit.webp)

[JSON 정렬]과 오른쪽 Slack 미리보기로 모양을 확인합니다. JSON 이 틀리면 편집기 아래에 오류가 뜨고 저장되지 않습니다. 미리보기는 Slack 의 모습을 근사한 것이라 실제 Slack 과 조금 다를 수 있습니다.

### 2.6 공지 등록

![공지 작성](docs/images/notice-edit.webp)

| 항목 | 설명 |
|---|---|
| 공지 이름 | 목록에서 구분하는 이름. 발송 내용이 아닙니다 |
| 채널 그룹 | 발송 대상. 고르면 소속 채널이 바로 아래에 보입니다 |
| 발송 봇 | 어느 봇 이름으로 보낼지 |
| 발송 방식 | Attachment(Block Kit 템플릿) / Plain(텍스트만, 템플릿 무시) |
| 시작일 · 종료일 | 이 기간에만 보냅니다 |
| 매일 발송 시각 | 시:분. 관리자가 정한 서비스 시간대 기준 |
| 발송 간격(일) | 1 = 매일, 3 = 시작일부터 3일마다. 예정 발송일이 화면에 계산돼 나옵니다 |
| 템플릿 변수 | 제목 · 본문 · 참고. 본문은 Markdown, 목록(`-`)은 Slack 글머리표로 바뀝니다 |
| 멘션 | `@here`(온라인 사용자) · `@channel`(채널 전체) |

- **[테스트 발송 (DM)]** 은 채널이 아니라 내 Slack DM 으로 실제와 같은 메시지를 보냅니다. Bugle 이메일이 Slack 이메일과 같아야 합니다.
- 목록은 「진행 중」 · 「종료됨」 탭으로 나뉘고, 행에 마우스를 올리면 Slack 미리보기가 뜹니다. 일반 사용자에게는 자기 공지만 보입니다.
- 발송 시각을 지나서 등록한 공지는 다음 발송일부터 나갑니다. 같은 분에 같은 공지는 한 번만 나갑니다.

![공지 목록](docs/images/notices.webp)

### 2.7 종료된 공지 · 재사용

종료일이 지난 공지는 발송이 끝난 기록이라 **수정할 수 없습니다.** 목록의 「종료됨」 탭에서 공지를 누르면 같은 화면이 읽기 전용으로 열리고, 저장 요청을 보내도 서버가 거부합니다. 발송 이력 보기와 삭제는 그대로 됩니다.

같은 내용으로 다시 보내려면 **[재사용]**(목록) 또는 **[재사용하기]**(공지 화면)를 누릅니다. 내용 · 채널 그룹 · 봇 · 템플릿 · 발송 시각 · 간격 · 멘션을 복사한 새 공지 등록 화면이 열리고, 발송 기간(시작일 · 종료일)만 새로 정하면 됩니다. 원래 공지와 그 이력은 그대로 남습니다. 재사용할 수 있는 공지는 볼 수 있는 공지(내 공지, 관리자는 전체)와 같습니다.

| 종료됨 탭 | 종료된 공지(읽기 전용) |
|---|---|
| ![종료된 공지 목록](docs/images/notices-ended.webp) | ![종료된 공지](docs/images/notice-locked.webp) |

### 2.8 발송 이력

[공지 관리]에서 공지의 [이력]을 누르면 채널마다 한 줄씩 SUCCESS / FAILED 와 오류가 나옵니다. 행 왼쪽 화살표로 펼치면 보낸 그대로의 Slack 미리보기와 원본 JSON 이 보입니다. 기간으로 걸러 성공 · 실패 건수를 확인합니다.

![발송 이력](docs/images/notice-history.webp)

| 오류 | 뜻 | 조치 |
|---|---|---|
| `not_in_channel` | 봇이 비공개 채널에 없음 | 채널에 봇 초대 |
| `channel_not_found` | 채널 ID 가 틀림 | [채널 관리]에서 ID 확인 |
| `invalid_auth` | 봇 토큰 문제 | 봇 등록자나 관리자에게 알림 |
| `invalid_blocks` | 템플릿 JSON 오류 | Block Kit Builder 로 검증 |

시간 초과 · 5xx 처럼 이미 게시됐을 수 있는 실패는 중복을 피하려고 다시 보내지 않습니다. Slack 호출 한도에 걸려 429(Too Many Requests)를 받으면 Slack 이 응답 헤더 `Retry-After` 로 알려 준 시간만큼 기다렸다가 다시 보냅니다.

---

## 3. 관리자 가이드

사이드바 [시스템] 그룹(사용자 관리 · 설정 · 감사 로그)은 ADMIN 에게만 보입니다. 공지 · 채널 · 템플릿 · 봇 화면은 사용자 가이드와 같고, 관리자는 모든 사용자의 것을 고치고 지울 수 있습니다.

### 3.1 권한

| 권한 | 할 수 있는 것 |
|---|---|
| ADMIN | 모든 화면. 모든 공지 · 봇 · 템플릿 · 채널 그룹 수정 · 삭제, 사용자 관리 · 설정 · 감사 로그 |
| USERS | 공지 · 채널 · 템플릿 · 봇 등록. 자기가 만든 것만 수정 · 삭제(수정 화면 진입도 같은 기준). 공지 목록은 자기 것만 |

권한은 화면이 아니라 서버가 요청마다 검사합니다. 초기 관리자는 설치 위저드에서 정해집니다([4.1](#41-설치-위저드)). 관리자가 한 명뿐인데 그 OTP 를 잃었다면, 같은 패스프레이즈로 설정 파일을 지우고 위저드를 다시 진행하면 기존 DB 를 그대로 쓰면서 같은 이메일을 관리자로 올리고 OTP 를 새로 등록합니다.

### 3.2 사용자 관리

「승인 대기」와 「승인된 사용자」 두 탭입니다.

![사용자 관리](docs/images/users.webp)

| 작업 | 방법과 결과 |
|---|---|
| 가입 승인 | 승인 대기 탭 → [승인]. 승인이 곧 본인 확인이라, 승인한 사용자는 첫 로그인에 바로 OTP 를 등록합니다 |
| 권한 변경 | 권한 열에서 ADMIN / USERS 를 골라 [변경]. 본인 계정은 바꿀 수 없습니다 |
| 잠금 해제 | 연속 실패 · 미사용으로 잠긴 계정을 풉니다. 실패 횟수를 0 으로, 미사용 기간은 해제한 시각부터 다시 셉니다 |
| OTP 초기화 | 기기 분실 · 교체. OTP 를 지우고 1회용 등록 코드를 발급합니다 |
| 등록 코드 발급 | OTP 미등록 계정. 재발급하면 이전 코드는 무효 |
| 비활성화 · 활성화 | 로그인만 막습니다. 기존 세션은 60초 안에 끊기고, 그 사람이 만든 공지는 계속 나갑니다 |
| 계정 삭제 | 비활성 계정만. 이름 · 이메일 · OTP · 조직을 지우는 익명화로, 만든 공지는 남고 작성자만 「(삭제된 사용자)」로 보입니다 |

상태 열에는 배지 하나(잠김 > 비활성 > OTP 미등록 > 활성)와 보조 줄(잠금 사유 — 연속 인증 실패 N회 · 미사용 N일 초과, 등록 코드 발급됨)이 붙고, 잠긴 행은 왼쪽에 붉은 띠가 생깁니다. 퇴사자는 비활성화 → 공지 인계 확인 → 계정 삭제 순서로 처리합니다.

### 3.3 OTP 등록 코드

OTP 가 없는 계정은 등록 코드로 본인을 확인한 뒤에만 QR 을 받습니다. 이메일만 알아서는 남의 계정에 OTP 를 먼저 등록할 수 없게 하는 장치입니다.

![등록 코드 발급](docs/images/enroll-code.webp)

| 항목 | 내용 |
|---|---|
| 형식 | 대문자 · 숫자 12자 `XXXX-XXXX-XXXX` (0 · O · 1 · I 제외). 입력할 때 하이픈 · 대소문자는 상관없습니다 |
| 유효 | 1회용. 기본 24시간, 연속 실패 허용 횟수(기본 5)만큼 틀리면 무효 |
| 보관 | DB 에는 해시만. 발급 화면에서 한 번만 보이고 다시 볼 수 없습니다 |
| 전달 | 메일 · 메신저 DM 처럼 Bugle 이 아닌 별도 채널로 본인에게만 |
| 대체 | 「Slack 본인 확인」이 켜져 있으면 사용자가 Slack DM 인증 코드로 대신 확인할 수 있습니다 |

사용자가 「관리자에게 등록 코드를 요청하세요」를 보았다면 [등록 코드 발급]으로 새 코드를 주면 됩니다.

### 3.4 설정

[설정] 화면에서 운영 설정을 바꿉니다. 항목과 기본값은 [4.3 운영 설정](#43-운영-설정)에 있습니다. 「재기동」 표시 항목은 저장 후 서버를 다시 띄워야 적용되고, 나머지는 저장 즉시 적용됩니다.

![설정](docs/images/settings.webp)

「Slack 본인 확인」을 끄기 전에, Slack 확인으로 자동 승인됐지만 아직 OTP 를 등록하지 않은 계정에는 [등록 코드 발급]을 해 두세요.

### 3.5 감사 로그

누가 · 언제 · 어디서(IP) 무엇을 했는지 남기고, 비밀값(토큰 · OTP · 코드 · 패스프레이즈)은 남기지 않습니다. 행위 · 이메일 · 기간으로 걸러 최근 300건을 봅니다.

![감사 로그](docs/images/audit.webp)

| 분류 | 행위 |
|---|---|
| 설치 | `SETUP_COMPLETE` · `OTP_ENROLL` |
| 로그인 | `LOGIN_SUCCESS` · `LOGIN_FAIL` · `LOGIN_LOCKED` · `LOGIN_BLOCKED` · `LOGOUT` |
| 등록 · 본인 확인 | `REGISTER` · `ENROLL_CODE_*` · `SLACK_CODE_*` |
| 사용자 관리 | `USER_APPROVE` · `USER_PRIVILEGE` · `USER_DEACTIVATE` · `USER_ACTIVATE` · `USER_DELETE` · `USER_UNLOCK` · `USER_OTP_RESET` |
| 설정 · 봇 | `SETTING_UPDATE` · `BOT_CREATE` · `BOT_UPDATE` · `BOT_DELETE` |

자동 삭제는 없으므로 보관 기간이 필요하면 DB 에서 `created_at` 기준으로 정리합니다.

### 3.6 문제 해결

| 문구 또는 증상 | 원인과 조치 |
|---|---|
| 사용자가 「로그인할 수 없습니다」 | 미등록 · 승인 대기 · 비활성 · 잠김(문구는 일부러 같음). 감사 로그 `LOGIN_BLOCKED` 로 사유 확인 → 승인 · 활성화 · 잠금 해제 |
| 「관리자에게 등록 코드를 요청하세요」 | 등록 코드 없음 · 만료 · 무효. [등록 코드 발급] |
| 「요청이 너무 많습니다」 | 인증 요청 레이트리밋(IP 당 분당 60회). 1분 뒤 재시도. 같은 NAT 뒤라면 신뢰 프록시 설정 확인 |
| 로그인이 유지되지 않음 | http 로 접속했는데 「HTTPS 사용」이 켜져 있음. HTTPS 로 접속하거나 설정을 끄고 재기동 |
| 발송 시각이 어긋남 | 서비스 시간대 확인 후 재기동 |
| `BUGLE_CONFIG_PASSPHRASE is required` | 재기동 때 패스프레이즈 누락. secret 으로 넣고 다시 띄움 |
| `invalid passphrase or file tampered` | 패스프레이즈가 다르거나 설정 파일이 바뀜. 처음 설치한 패스프레이즈 사용 |
| `permission too open` | `chmod 600 data/config.enc.json` · `chmod 700 data` |
| 「메타DB 스키마가 이 버전과 다릅니다」 | 안내된 컬럼 · 테이블을 릴리스의 마이그레이션 파일대로 DBA 가 반영한 뒤 기동 |

상태 확인은 `GET /health`(정상이면 `bugle is OK.`), 로그는 표준 출력입니다. 스케줄러는 매분 발송 결과를 남깁니다.

---

## 4. 설치와 운영

### 4.1 설치 위저드

설정 파일이 없으면 설치 모드로 기동하고, 1회용 `setup_token` 을 stderr 에 출력합니다. 토큰 없이는 `/setup` 이 열리지 않고, 설치가 끝나면 설치 엔드포인트를 닫습니다.

| 단계 | 입력 · 동작 |
|---|---|
| 1. 메타DB | 호스트 · 포트 · DB · TLS, 서비스 계정(운영, DML 만), 설치 계정(선택, DDL) · 서비스 계정 생성 여부 → [연결 테스트] |
| 2. 관리자 · 보안 | 초기 관리자 이메일(필수) · 이름 · 조직, 패스프레이즈(8자 이상), 운영 설정 초기값(시간대 · HTTPS · Slack 본인 확인) |
| 3. 확인 | DB · 스키마 · 서비스 계정 생성, 마스터 키 준비, 초기 관리자 등록. 설치 계정은 이 요청 안에서만 쓰고 설정 파일 · DB · 로그에 남기지 않음 |
| 4. 관리자 OTP | QR 스캔 후 6자리 코드 확인 → 설정 파일 작성 → 「설정을 적용하고 있습니다」 화면에서 정상 모드가 뜰 때까지 기다렸다가 로그인 화면으로 이동(재시작 없음) |

| 1단계 메타DB | 4단계 관리자 OTP |
|---|---|
| ![설치 위저드 1단계](docs/images/setup-1.webp) | ![설치 위저드 4단계](docs/images/setup-4.webp) |

| DB 상태 | 위저드 동작 |
|---|---|
| DB 없음 | 설치 계정으로 `CREATE DATABASE` → 내장 스키마 생성 |
| 빈 DB | 내장 스키마(`migrations/0001_init.sql`) 생성 |
| Bugle 스키마 있음 | 그대로 사용. 기존 마스터 키가 이번 패스프레이즈로 풀리는지 확인(다르면 거부) |
| 다른 테이블만 있음 | 거부 |

DDL 권한을 줄 수 없는 조직은 DBA 가 `migrations/0001_init.sql` 과 서비스 계정(`SELECT, INSERT, UPDATE, DELETE ON bugle.*`)을 먼저 만들고, 위저드에서 설치 계정을 비워 둡니다.

### 4.2 실행 옵션 · 패스프레이즈

| 종류 | 이름 | 의미 | 기본 |
|---|---|---|---|
| 환경변수 | `BUGLE_CONFIG_PASSPHRASE` | 설정 파일 · 마스터 키 패스프레이즈. 재시작 때 필요(첫 설치는 위저드 폼) | — |
| 플래그 | `-port` | HTTP 포트 | `4000` |
| 플래그 | `-config-file` | 암호화 설정 파일 경로 | `./data/config.enc.json` |

그 밖의 값은 환경변수로 받지 않습니다 — 위저드 초기값 → [설정] 화면([4.3](#43-운영-설정)). 작업 디렉터리에 `web/views` · `web/public` 이 있어야 합니다(이미지는 `/app`).

패스프레이즈는 실행 구문 · Dockerfile · compose 파일에 적지 않습니다.

| 실행 환경 | 방법 |
|---|---|
| Docker / Compose | 0600 권한 `secrets/bugle.env`(git · 이미지 제외)를 `--env-file` · `env_file` 로, 또는 Docker secret |
| Kubernetes | Secret → `env.valueFrom.secretKeyRef` |
| systemd | `EnvironmentFile=/etc/bugle/bugle.env`(root 소유 0600) |

서버는 읽은 뒤 자기 프로세스 환경에서 지웁니다.

> **패스프레이즈를 잃으면 설정 파일도, 봇 토큰 · OTP 도 복구할 수 없습니다.** 마스터 키는 패스프레이즈로 감싸 DB 에 두므로 DB 덤프만으로는 풀리지 않습니다. 설정 파일만 잃었다면 같은 패스프레이즈로 위저드를 다시 하면 됩니다.


### 4.3 운영 설정

관리자 [설정] 화면(`/admin/settings`)에서 바꾸고 `system_settings` 에 저장합니다.

| 키 | 항목 | 기본 | 적용 |
|---|---|---|---|
| `server_timezone` | 서비스 시간대(IANA) — 발송 시각 · 오늘 판단 · DB 세션 `time_zone` | `Asia/Seoul` | 재기동 |
| `cookie_secure` | HTTPS 사용 — 세션 · CSRF 쿠키 `Secure` + HSTS | `false` | 재기동 |
| `trusted_proxies` | 신뢰 프록시 IP/CIDR(쉼표). 이 대역에서 온 요청만 IP 헤더를 믿음 | (없음) | 재기동 |
| `proxy_header` | 클라이언트 IP 헤더 | `X-Forwarded-For` | 재기동 |
| `slack_verify` | Slack 본인 확인(가입 자동 승인 · 등록 코드 대신 DM 코드로 본인 확인) | `true` | 즉시 |
| `login_max_failures` | 로그인 연속 실패 허용 횟수(3~20). OTP 등록 코드 실패 한도도 같은 값 | `5` | 즉시 |
| `enroll_code_ttl_hours` | OTP 등록 코드 유효 시간(1~168시간) | `24` | 즉시 |
| `session_idle_minutes` | 세션 유휴 만료(10~480분). 활동 중에는 자동 연장, 만료 5분 전 경고 | `60` | 즉시 |
| `inactive_lock_days` | 미사용 계정 잠금(일). 마지막 로그인 · 승인 · 잠금 해제 · 재활성 뒤 이 기간 동안 로그인하지 않으면 잠금. 초기 관리자는 제외. 0 = 사용 안 함, 7~365 | `90` | 즉시 |
| `pending_expire_days` | 승인 대기 자동 만료(일). 가입 신청 후 이 기간 동안 승인되지 않으면 비활성화. 0 = 사용 안 함, 1~365 | `30` | 즉시 |
| `debug_log` | 디버그 로그 | `false` | 즉시 |
| (설정 파일) `db_tls` | 메타DB TLS | 사용 안 함 | 재기동 |

설정 변경은 항목마다 감사 로그에 남습니다. Slack 봇 토큰은 [봇 관리]에서 바꿉니다(암호화 저장, 화면에 다시 보여주지 않음).

### 4.4 메타DB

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

- 계정: 서비스 계정 `SELECT, INSERT, UPDATE, DELETE ON bugle.*` · 설치 계정(설치 때만) `CREATE` 등 DDL + `CREATE USER` · `GRANT OPTION`
- **스키마 확인**: 서버는 기동 시 이 버전이 쓰는 컬럼 · 테이블이 있는지 확인하고, 없으면 빠진 항목을 알리며 기동을 멈춥니다(서비스 계정은 DDL 을 실행하지 않음). 스키마 변경은 `migrations/` 의 번호 붙은 파일로 배포합니다.
- 메타DB TLS: RDS 등 공인 인증서면 `true`, 사설 인증서면 `skip-verify`(암호화만), 혼재 환경이면 `preferred`. [설정] 화면에서 바꾸면 설정 파일을 다시 쓰고 재기동 후 적용됩니다.
- 문자셋 `utf8mb4` / `utf8mb4_general_ci`. 세션 `time_zone` 은 앱이 맞추므로 DB 서버 타임존(RDS 기본 UTC 등)은 바꾸지 않아도 됩니다.
- **패스프레이즈를 잃으면 설정 파일도 봇 토큰 · OTP 도 복구할 수 없습니다.** 설정 파일만 잃었다면 같은 패스프레이즈로 Setup 을 다시 하면 됩니다(마스터 키는 DB 에 있음).

### 4.5 네트워크

| 방향 | 대상 | 포트 |
|---|---|---|
| 인바운드 | 사용자 브라우저 → Bugle | 4000 (앞단 LB/프록시 권장, HTTPS 종료 후 [설정] 「HTTPS 사용」 · 「신뢰 프록시 대역」) |
| 아웃바운드 | Bugle → 메타DB | 3306 |
| 아웃바운드 | Bugle → `slack.com` (Slack Web API) | 443 |

AWS IAM 권한은 필요 없습니다.

### 4.6 Slack App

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

### 4.7 업그레이드

1. 릴리스에 스키마 변경이 있으면 서버를 바꾸기 전에 DBA 가 반영합니다(서비스 계정에는 DDL 권한이 없음). 빠진 컬럼 · 테이블이 있으면 서버가 항목을 알리고 멈춥니다.
2. 이미지를 바꾸고 재기동합니다. `./data` 볼륨과 패스프레이즈 secret 은 그대로 둡니다.
3. 평문으로 남은 봇 토큰 · OTP 비밀키는 기동할 때 자동으로 암호화됩니다.

미사용 계정 잠금이 들어가기 전 버전으로 설치한 DB 는 아래 두 컬럼을 먼저 추가합니다(정의는 `migrations/0001_init.sql` 과 같음). 초기 관리자 기록이 없으면 서버가 가장 먼저 만든 관리자를 초기 관리자로 정합니다.

```sql
ALTER TABLE users
  ADD COLUMN `lock_reason` varchar(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '잠금 사유 (FAILURES=연속 실패 · INACTIVE=미사용, 해제하면 NULL)' AFTER `locked_yn`,
  ADD COLUMN `inactive_base_dt` datetime DEFAULT NULL COMMENT '미사용 잠금 기준 일시 (승인 · 잠금 해제 · 재활성 시각 — 마지막 로그인과 함께 판단)' AFTER `lock_reason`;
```

### 4.8 다른 조직에 설치할 때 바꿀 것

| 항목 | 위치 | 방법 |
|---|---|---|
| 메타DB · 계정 · TLS | Setup 위저드 | 설치 시 입력 (코드 수정 없음) |
| 시간대 · HTTPS · Slack 본인 확인 | Setup 위저드 → [설정] 화면 | 설치 시 초기값, 이후 화면에서 변경 |
| 신뢰 프록시 · IP 헤더 | [설정] 화면 | 앞단 LB · 프록시 대역 |
| 패스프레이즈 주입 | 실행 환경 secret | [4.2](#42-실행-옵션--패스프레이즈) |
| 이미지 레지스트리 | `Dockerfile` ARG · `ci.yml` | `--build-arg` 또는 워크플로 수정 |
| 로그인 화면 이메일 예시 | `web/views/login.html` placeholder (`you@example.com`) | 조직 도메인으로 수정(선택) |

---

## 5. 개발

### 5.1 준비물

- Go 1.26+
- MySQL 8.x (로컬 설치, 예: `brew install mysql@8.0`) — root 계정을 Setup 의 설치 계정으로 씁니다
- (선택) Slack 워크스페이스 + 봇 토큰 — 없어도 화면 · 등록 · 스케줄러 · 실패 이력까지 확인할 수 있습니다

### 5.2 로컬 실행

클라우드 · Slack 없이 로컬 MySQL 하나로 소스를 직접 실행합니다.

```bash
# 1) 빌드 · 테스트
go mod tidy
go vet ./... && go test ./...

# 2) 첫 실행 — 설정 파일이 없으면 Setup 모드, 로그에 setup_token 출력 (환경변수 불필요)
go run ./cmd/bugle -port 4000
# 브라우저: http://localhost:4000/setup?setup_token=<로그의 토큰>
```

Setup 입력값(로컬 예):

| 항목 | 값 |
|---|---|
| Host / Port / Database / TLS | `127.0.0.1` / `3306` / `bugle` / 사용 안 함 |
| 서비스 계정 | `bugle` / `bugle` |
| 설치 계정 | `root` / (로컬 root 비밀번호) |
| 서비스 계정 생성 | 체크 (호스트 `%`) |
| 초기 관리자 | 내 이메일 (예: `you@example.com`) |
| 패스프레이즈 | 8자 이상 (예: `dev-passphrase`) |
| HTTPS · Slack 본인 확인 | 끔 · 끔 (로컬은 http · Slack 없음) |

마지막 단계에서 관리자 OTP 를 등록하면 같은 프로세스가 정상 모드로 넘어가고 로그인 화면이 열립니다.

```bash
# 3) 다시 띄울 때 — 패스프레이즈를 환경변수로 (명령줄 · 셸 히스토리에 값을 남기지 않음)
read -rs BUGLE_CONFIG_PASSPHRASE && export BUGLE_CONFIG_PASSPHRASE
go run ./cmd/bugle -port 4000

# 4) (선택) 샘플 데이터 — 시스템 봇(가짜 토큰) · 템플릿 · 채널 2개 · 그룹 · 7일 공지
mysql -h 127.0.0.1 -u root -p bugle < dev/sample-data.sql
# 다음 기동 때 가짜 봇 토큰이 자동으로 암호화됩니다.
```

- 로그인: 초기 관리자 이메일 → OTP 코드 → 대시보드
- 가입 테스트: Slack 본인 확인이 꺼져 있으면 가입 → 승인 대기 → 관리자가 [사용자 관리]에서 승인 → 첫 로그인에 OTP 등록
- 잠금 테스트: OTP 를 5번 틀리면 잠기고, 관리자가 [사용자 관리]에서 [잠금 해제]
- 등록 코드 테스트: [사용자 관리]에서 [OTP 초기화] → 화면에 한 번 나온 코드를 복사 → 그 사용자로 로그인 → 등록 코드 입력 → OTP 재등록
- 발송: 가짜 토큰이면 `notice_history` 에 FAILED(`invalid_auth`)로 남습니다. 실제 발송은 [Slack 봇]에서 진짜 토큰으로 바꾸고 채널 ID 를 실제 값으로 바꾸세요.
- 처음부터 다시: `rm data/config.enc.json` 후 `DROP DATABASE bugle;`
- 이전 버전으로 만든 로컬 DB 는 스키마가 달라 기동이 멈춥니다 — `rm data/config.enc.json` 후 DB 를 지우고 다시 설치합니다.
- 레포 루트에서 실행합니다(`web/` · `data/` 를 작업 디렉터리 기준으로 읽음). 바이너리는 `go build -o bugle ./cmd/bugle`.
- 템플릿 수정을 바로 보려면 `cmd/bugle/server.go` 의 `html.New(...)` 뒤에 `engine.Reload(true)` 를 넣습니다. CSS/JS 수정 시 `layout.html` 의 `?v=N` 을 올립니다.
- 인라인 `<script>` 는 `nonce="{{.cspNonce}}"` 를 붙여야 실행됩니다(CSP). `onclick=` 같은 인라인 이벤트 속성은 쓰지 않고, 삭제 확인은 `<form data-confirm="문구">` 로 씁니다.

### 5.3 Docker 로 띄울 때 (선택)

```bash
mkdir -p secrets && (umask 077; read -rsp 'passphrase: ' p && printf 'BUGLE_CONFIG_PASSPHRASE=%s\n' "$p" > secrets/bugle.env)
docker compose -f docker-compose.dev.yml up -d --build
docker compose -f docker-compose.dev.yml logs bugle   # setup_token 확인
# http://localhost:4000/setup?setup_token=<토큰>
# Setup: host=meta-db db=bugle 서비스 계정 bugle/bugle · 설치 계정 root/root · 서비스 계정 생성 체크
```

`secrets/` 는 git · 이미지에서 제외됩니다. 초기화는 `down -v`.

### 5.4 이미지 · CI

- `Dockerfile` — 멀티 스테이지(공개 `golang:1.26-alpine` → `alpine:3.22`), 비루트 사용자, `tzdata` 포함. 미러 레지스트리는 `--build-arg GO_IMAGE=... RUNTIME_IMAGE=...`
- 런타임 이미지에 `web/views` · `web/public` 을 복사합니다(템플릿은 파일에서 읽음). 설정 파일은 `/app/data` 볼륨.
- `.github/workflows/ci.yml` — PR/푸시마다 `go vet` · `go test` · `govulncheck`(취약점 있으면 실패) · `gosec`(High), main · 태그 푸시 때 GHCR(`ghcr.io/<owner>/bugle`)에 이미지 푸시
- `.github/dependabot.yml` — Go 모듈(주간) · GitHub Actions · Docker 베이스 이미지(월간). 올린 뒤 로컬에서 설치 · 로그인 · 공지 발송 확인

### 5.5 기술 스택 · 구조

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

```
bugle/
├── cmd/bugle/server.go # 진입점 — 설정 로드 → Setup 모드 또는 정상 모드(DI · 라우트 · cron · 종료)
├── migrations/             # 0001_init.sql (바이너리 내장, 설치 위저드가 실행) + embed.go
├── dev/                    # 로컬 개발용 SQL (meta-grants.sql · sample-data.sql)
├── docs/                   # slack-app-manifest.yaml (Slack App 매니페스트) · images/ (README 스크린샷)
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

## 6. 보안

보안 점검 항목별 결과입니다. 취약점 제보는 [SECURITY.md](SECURITY.md) 를 따릅니다.

| 항목 | 상태 | 조치 |
|---|---|---|
| 로그인 OTP · 첫 OTP 등록 본인 확인 | 조치 | 관리자는 설치 위저드에서 OTP 등록, 사용자는 관리자 발급 1회용 등록 코드(해시 저장 · 상수 시간 비교 · 만료 · 실패 횟수 무효) 또는 Slack DM 인증 코드 확인 후 등록, 셀프 가입은 관리자 승인 |
| 연속 실패 잠금 · 인증 레이트리밋 | 조치 | `users.login_fail_count` · `locked_yn`(설정 임계값, 관리자 해제) + `POST /auth/*` IP 기준 분당 60회 |
| 미사용 계정 잠금 | 조치 | 마지막 로그인(또는 승인 · 해제 · 재활성) 뒤 설정 일수(기본 90일) 동안 쓰지 않은 계정을 매시 점검과 로그인 시도 때 잠금(`lock_reason=INACTIVE`, 감사 로그). 설치 때 등록한 초기 관리자만 제외 |
| 승인 대기 자동 만료 | 조치 | 가입 신청 후 설정 일수(기본 30일) 동안 승인되지 않은 신청을 비활성화(감사 로그) |
| 세션 쿠키 · 세션 고정 · 로그아웃 | 조치 | HttpOnly · SameSite=Lax · Secure(설정), 유휴 만료(설정, 기본 60분 · 활동 시 연장), 로그인 성공 시 세션 ID 재발급, `POST /auth/logout` 서버 세션 삭제 |
| 토큰 · 코드 상수 시간 비교 | 양호 | Setup 토큰 · Slack 인증 코드 해시 `crypto/subtle` |
| 서버 권한 검사 · IDOR | 조치 | 모든 API 서버 검사(policy), 봇 수정 화면도 작성자 · ADMIN 검사 |
| 상태 변경 GET 금지 · CSRF | 조치 | 로그아웃 POST 전환, 전역 CSRF 토큰 + SameSite |
| SQL 바인딩 · 식별자 검사 | 양호 | sqlx 바인딩, 설치 시 DB · 계정 · 호스트 정규식 |
| HTML 이스케이프 | 양호 | html/template, Slack 미리보기 이스케이프 |
| 파일 경로 · 다운로드 | 해당 없음 | 사용자 입력 경로 · 다운로드 기능 없음 |
| 요청 본문 크기 | 조치 | 1 MiB(Setup 64 KiB) |
| 보안 헤더 | 조치 | CSP(script-src self + 요청별 nonce · style-src self — 인라인 스크립트 · 스타일 · 이벤트 속성 없음, Argus CSS · Phosphor · 폰트 self-host, 외부 CDN 없음) · nosniff · X-Frame-Options DENY · frame-ancestors 'none' · Referrer-Policy same-origin · Permissions-Policy(카메라 · 마이크 · 위치 등 차단) · Cross-Origin-Opener-Policy · Cross-Origin-Resource-Policy same-origin · HTTPS 면 HSTS |
| 1회성 비밀값 응답 캐시 | 조치 | 정적 자원 외 모든 응답 `Cache-Control: no-store`(설치 QR · 등록 코드 화면 포함) |
| 오류 응답 내부 정보 | 조치 | 전역 오류 응답을 상태별 일반 문구로, 가입 DB 오류 문구 숨김. 공지 · 채널 · 템플릿 · 봇 화면의 실패 안내는 `httperror.SafeMessage` 로 DB · 네트워크 오류를 일반 문구로 바꾸고 상세는 로그에만(관리자 화면은 원문 유지) |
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
- 민감 컬럼: `enc:v1:<base64(nonce+ciphertext)>`, 접두어 없는 값은 이전 버전의 평문으로 읽고 기동 시 암호화

---

## 7. 알려진 제약

- 메시지 템플릿 변수는 `<키>` 문자열 치환이라 템플릿 JSON 안의 같은 문자열도 바뀝니다.
- `notice_history.send_channel_ids` 는 이전 버전 호환 컬럼입니다(안정화 후 DROP 가능).
- 봇 토큰 컬럼은 `varchar(300)` 이라 암호문 기준 약 190자 이하 토큰만 저장됩니다(일반 `xoxb-` 토큰은 60자 안팎).
- OTP 코드 재사용(같은 30초 구간 안에서 같은 코드로 다시 로그인)은 막지 않습니다.
- 「Slack 본인 확인」이 켜진 동안 Slack 확인으로 자동 승인된 계정이 OTP 를 등록하기 전에 Slack 을 끄면, 그 계정의 첫 등록은 관리자 승인 계정과 같이 바로 진행됩니다. Slack 을 끄기 전에 OTP 미등록 계정에는 [등록 코드 발급]을 하세요.
- 로그인 문구는 계정 상태와 무관하게 같지만, OTP 를 등록한 활성 계정은 OTP 입력 화면으로 넘어가므로 화면 흐름으로는 활성 계정 여부를 알 수 있습니다(연속 실패 잠금 · 레이트리밋으로 대입 공격을 막음).
- 레이트리밋은 인스턴스 메모리 기준입니다(여러 대로 띄우면 대수만큼 늘어남). 계정 잠금은 DB 기준이라 인스턴스와 무관합니다.
- 승인 대기 자동 만료로 비활성화된 신청이 남아 있으면 같은 이메일로 다시 가입할 수 없습니다. 관리자가 [사용자 관리] 승인 대기 탭에서 삭제하면 다시 가입할 수 있습니다.
- Fiber v2 기반 이전 버전에서 올리면 기존 로그인 세션이 모두 끊깁니다(세션을 `session:<ID>` 키로 저장). 한 번 다시 로그인하면 되고, 남은 이전 세션 행은 만료 시각에 지워집니다.
- 감사 로그는 자동으로 지우지 않습니다. 보관 기간이 필요하면 DBA 가 `created_at` 기준으로 정리합니다.

---

## License · 상표

- Bugle 은 Apache License 2.0 입니다 — [LICENSE](LICENSE)
- 함께 들어 있는 글꼴 · 아이콘 · JavaScript · Go 모듈의 저작권과 라이선스는 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) 에 있습니다.
- Slack 은 Slack Technologies, LLC 의 상표입니다. Bugle 은 Slack API 를 쓰는 독립 오픈소스로, Slack 이 만들거나 보증 · 후원하지 않으며 Slack 과 제휴 관계가 없습니다.

  *Slack is a trademark and service mark of Slack Technologies, LLC, registered in the U.S. and in other countries. Bugle is not affiliated with, endorsed by, or sponsored by Slack.*
