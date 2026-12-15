# dockreaper

Docker 환경을 감시하여 일정 기간 사용되지 않은 리소스(중지된 컨테이너, 장시간 유휴 상태의 실행 중 컨테이너, 미사용 이미지·네트워크·빌드 캐시)를 추적하고 안전하게 정리하는 Go CLI 및 상시 감시 에이전트입니다.

[hillfolk/go-cli-app-template](https://github.com/hillfolk/go-cli-app-template) 기반으로 제작되어 Cobra 명령어 구조, Bubble Tea 진행 상황 TUI(비터미널 환경 자동 평문 폴백), SQLite(순수 Go `modernc.org/sqlite`) 상태 추적, `golangci-lint`, GoReleaser, distroless Docker 이미지를 기본 지원합니다.

## 주요 기능

- **감시·정리 대상 리소스**
  - **중지된 컨테이너 (`containers`)**: `FinishedAt`(또는 `Created`) 기준으로 일정 기간(`unused_after`) 이상 중지된 컨테이너 삭제
  - **장시간 유휴 실행 컨테이너 (`idle_containers`)**: 실행 중(`running`)이지만 지정 시간(`idle_after`) 동안 CPU·네트워크 I/O·블록 I/O가 모두 임계치 이하인 컨테이너를 안전하게 중지(`stop`) 또는 중지 후 삭제(`stop_and_remove`)
  - **미사용 이미지 (`images`)**: 어떤 컨테이너에서도 참조하지 않는 이미지 추적 및 정리
  - **미사용 네트워크 (`networks`)**: 연결된 컨테이너가 없는 사용자 정의 네트워크 정리 (`bridge`, `host`, `none`, `ingress`, `docker_gwbridge`는 항상 보호)
  - **빌드 캐시 (`build_cache`)**: BuildKit 미사용 빌드 캐시 조회 및 `prune`
- **보호(제외) 규칙**
  - **자기 보호 (`protect_self`)**: `dockreaper`가 컨테이너로 실행 중일 때 자기 자신은 절대 중지·삭제하지 않음
  - **키워드 제외 (`exclude.keywords`)**: 컨테이너 이름, 이미지명, 네트워크명, Compose 프로젝트/서비스 라벨에 특정 키워드(예: `postgres`, `mysql`, `redis`, `prod`)가 포함되면 대소문자 구분 없이 보호
  - **라벨 및 패턴 제외**: `dockreaper.keep=true` 라벨, glob(`db-*`), 정규식(`re:^critical-.*`) 지원
  - **Docker Events 연동**: `watch` 모드에서 `start`, `restart`, `exec_start`, `attach` 등의 이벤트를 감지하면 즉시 유휴 타이머를 초기화
- **SQLite 기반 상태 추적 & 감사 이력**
  - `tracked_resources` 테이블에 리소스별 미사용/유휴 시작 시각과 직전 통계 카운터를 영속 저장 (에이전트 재시작 후에도 기간 유지)
  - `cleanup_history` 테이블에 실행/dry-run 내역, 회수 용량, 실패 사유를 기록
- **안전장치 및 알림**
  - `--dry-run` 미리보기, `config init`으로 생성되는 예시 YAML 기본 `dry_run: true`
  - Slack / Discord / Generic JSON Webhook 알림 지원

## 요구 사항

- Go 1.26 이상 (소스 빌드 시)
- Docker Engine (Unix 소켓 `/var/run/docker.sock` 또는 `DOCKER_HOST` TCP/HTTP)

## 설치 및 빌드

```bash
# 의존성 정리
go mod tidy

# 빌드 (Makefile 사용 — 버전 메타데이터 자동 주입)
make build

# 테스트 (race detector)
make test

# 린트
make lint
```

### Docker로 실행하기

`Dockerfile`은 `gcr.io/distroless/static-debian12:nonroot` 기반 정적 바이너리 이미지를 생성합니다.

```bash
docker build -t dockreaper .

# Docker 소켓과 SQLite 영속 볼륨, 설정 파일 마운트 예시
docker run -d \
  --name dockreaper \
  --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v dockreaper-data:/data \
  -v $(pwd)/dockreaper.yaml:/etc/dockreaper/dockreaper.yaml:ro \
  -e DOCKREAPER_DB_DSN=/data/dockreaper.db \
  dockreaper watch --config /etc/dockreaper/dockreaper.yaml
```

> **참고:** 컨테이너 환경에서 `/var/run/docker.sock` 접근 권한이 필요한 경우 호스트의 `docker` 그룹 GID를 `--group-add`로 전달하세요.

## 빠른 시작 & 명령어

### 1. 설정 파일 생성 및 검증 (`config`)

```bash
# 주석이 포함된 기본 설정 파일 생성 (초기 dry_run: true)
dockreaper config init -o dockreaper.yaml

# 설정 유효성 검사
dockreaper config validate --config dockreaper.yaml
```

### 2. 비파괴 조회 (`scan`)

```bash
# 정리 대상 후보 조회 (Docker 상태 변경 없음)
dockreaper scan --config dockreaper.yaml

# 보호된 리소스 사유까지 함께 확인
dockreaper scan --config dockreaper.yaml --show-protected

# JSON 출력 및 임시 제외 키워드 추가
dockreaper scan --json --exclude-keyword postgres --exclude-keyword redis
```

### 3. 1회성 정리 (`clean`)

```bash
# Dry-run으로 먼저 시뮬레이션
dockreaper clean --config dockreaper.yaml --dry-run

# 실제 정리 실행 (터미널에서는 Bubble Tea TUI 표시)
dockreaper clean --config dockreaper.yaml --dry-run=false

# CI/파이프 등에서 평문 로그 출력 강제
dockreaper clean --config dockreaper.yaml --dry-run=false --no-tui
```

### 4. 상시 감시 에이전트 (`watch`)

```bash
# 10분 간격으로 감시 및 정리 실행 (SIGINT/SIGTERM으로 안전 종료)
dockreaper watch --config dockreaper.yaml --interval 10m

# 감시 전용(dry-run) 모드로 에이전트 동작 검증
dockreaper watch --config dockreaper.yaml --dry-run
```

### 5. 추적 상태 및 정리 이력 조회 (`status`, `history`, `version`)

```bash
# SQLite에 기록된 리소스별 미사용/유휴 경과 시간 확인
dockreaper status
dockreaper status --type container

# 정리 감사 이력 조회
dockreaper history --limit 30
dockreaper history --include-dry-run --json

# 버전 정보 확인
dockreaper version
```

## YAML 설정 예시

전체 옵션과 상세 주석은 [configs/dockreaper.example.yaml](configs/dockreaper.example.yaml)을 참고하세요.

```yaml
docker_host: unix:///var/run/docker.sock
db_dsn: ./dockreaper.db
dry_run: true

interval: 10m
watch_events: true
run_on_start: true
log_format: text # text | json
concurrency: 4

containers:
  enabled: true
  unused_after: 72h # 3d

idle_containers:
  enabled: true
  idle_after: 24h
  max_cpu_percent: 1.0
  max_network_bytes_delta: 10KB
  max_block_io_bytes_delta: 10KB
  action: stop # stop | stop_and_remove
  stop_timeout: 30s

images:
  enabled: true
  unused_after: 7d
  dangling_only: false
  fallback_to_created: true

networks:
  enabled: true
  unused_after: 3d
  fallback_to_created: true

build_cache:
  enabled: true
  unused_after: 7d
  all: true
  keep_storage: 0

exclude:
  protect_self: true
  keywords:
    - postgres
    - mysql
    - redis
    - prod
  labels:
    dockreaper.keep: "true"
  name_patterns: []
  image_patterns: []

notifications:
  webhook:
    enabled: false
    url: ""
    format: generic # generic | slack | discord
    notify_on_empty: false
    notify_on_dry_run: false
    timeout: 10s
```

### 환경변수 오버라이드

| 환경변수 | 설명 |
| --- | --- |
| `DOCKREAPER_CONFIG` | 기본 설정 파일 경로 |
| `DOCKER_HOST` | Docker 데몬 엔드포인트 오버라이드 |
| `DOCKREAPER_DB_DSN` | SQLite DB 경로/DSN 오버라이드 |
| `DOCKREAPER_WEBHOOK_URL` | Webhook URL 설정 및 활성화 |
| `DOCKREAPER_DRY_RUN` | `true` / `false`로 dry-run 모드 강제 |
| `DOCKREAPER_LOG_FORMAT` | `text` 또는 `json` |

## 프로젝트 구조

```
.
├── main.go                          # 진입점
├── cmd/                             # Cobra 서브커맨드 (scan, clean, watch, status, history, config, version)
├── app/
│   ├── app.go                       # 의존성 조립 (App)
│   ├── config/                      # YAML 설정, Duration/ByteSize 파서, 검증
│   ├── docker/                      # stdlib net/http 기반 Docker Engine REST API 클라이언트 & 통계 계산
│   ├── store/                       # SQLite(sqlx + modernc.org/sqlite) 리포지토리 (tracked_resources, cleanup_history)
│   ├── policy/                      # 보호 규칙 평가기 (자기 보호, 키워드, 라벨, glob/정규식)
│   ├── notify/                      # Webhook 알림 (Generic, Slack, Discord)
│   ├── reaper/                      # 감시·유휴 판정·정리 엔진 및 progress.Handler 어댑터
│   └── client/                      # resty 기반 HTTP 클라이언트 래퍼
├── internal/progress/               # Bubble Tea TUI 및 PlainReporter 추상화
├── configs/dockreaper.example.yaml  # 예시 설정 파일
├── Makefile
├── Dockerfile
├── .goreleaser.yaml
└── .golangci.yml
```
