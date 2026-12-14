# dotfiles

Nix flake configuration for my machines.

## Hosts

| Host | Platform | Description |
|------|----------|-------------|
| `dfjay-laptop` | aarch64-darwin | macOS (nix-darwin) |
| `dfjay-desktop` | x86_64-linux | NixOS desktop (COSMIC DE) |
| `vps` | x86_64-linux | NixOS VPS (nginx, sing-box, WARP) |
| `router` | mediatek/filogic | OpenWrt GL-MT6000 (image builder) |

## Stack

- **[Nix Flakes](https://nixos.wiki/wiki/Flakes)** + **[flake-parts](https://github.com/hercules-ci/flake-parts)** — reproducible builds
- **[home-manager](https://github.com/nix-community/home-manager)** — user environment & dotfiles
- **[nix-darwin](https://github.com/LnL7/nix-darwin)** — macOS system configuration
- **[Stylix](https://github.com/danth/stylix)** — system-wide theming
- **[sops-nix](https://github.com/Mic92/sops-nix)** — secrets management (Age + PGP/YubiKey)
- **[Colmena](https://github.com/zhaofengli/colmena)** — remote deployment
- **[Lanzaboote](https://github.com/nix-community/lanzaboote)** — Secure Boot
- **[Disko](https://github.com/nix-community/disko)** — declarative disk partitioning

## Structure

```
.
├── flake.nix          # Flake entrypoint
├── hosts/             # Per-machine configurations
│   ├── dfjay-laptop/  # macOS
│   ├── dfjay-desktop/ # NixOS desktop
│   ├── vps/           # NixOS server
│   └── router/        # OpenWrt image builder
├── modules/           # Reusable NixOS/home-manager modules
│   ├── de/            # Desktop environments (COSMIC, GNOME, KDE)
│   ├── languages/     # Dev toolchains (Go, Rust, Python, JS, ...)
│   ├── shell/         # Shell configs (Zsh, Nushell, Fish)
│   └── *.nix          # Individual tool modules
├── secrets/           # SOPS-encrypted secrets
└── Justfile           # Common tasks
```

## Usage

```bash
# Update flake inputs
just up

# Apply configuration (macOS)
nh darwin switch .

# Apply configuration (NixOS)
nh os switch .

# Deploy to remote host
colmena apply

# Build OpenWrt image
hosts/router/build.sh

# Garbage collect old generations
just gc
```

## Локальные автоматизации macOS

[Расписание](modules/local-automations.nix) использует прежние шесть меток launchd.
Home Manager связывает `~/.local/libexec/dvk-job` с [диспетчером](scripts/native/scripts/dvk-job.sh).
[Основной пакет](scripts/native/default.nix) собирается стандартной библиотекой Go.
[Мост Telegram](scripts/native/telegram.nix) использует также закреплённый x/net.
Сборка выполняется при подготовке поколения. Запуски по расписанию обходятся без
компилятора и виртуального окружения. Настройки получателя и рабочие данные остаются в HOME.

До первой активации из корня репозитория проверь расписание, тесты и сборку.
Сборка без активации может скачать зависимости Nix. Во время тестов доставка имитируется.

```bash
bash scripts/local-automations/check-nix.sh --test &&
bash scripts/local-automations/check-nix.sh &&
bash scripts/local-automations/test-legacy-agents.sh &&
bash scripts/local-automations/test-pr-hook.sh &&
bash scripts/local-automations/test-codex-profiles.sh &&  # требуется jaq
bash scripts/native/test.sh &&
(cd scripts/native/telegram && DVK_TEST_UNIX=1 go test -count=1 -timeout 90s ./...) &&
darwin-rebuild build --flake .#MacBook-Air-daniil
```

После активации повтори проверку расписания, затем `codex-all --check` и
`dvk-guard --watch --dry-run`. Перед первой заменой локальных plist активация сохраняет их в
`~/.local/state/dvk/launchd.*`. При ошибке возвращает файлы незагруженных задач
и повторно загружает ранее активные. Если повторная загрузка не удалась,
путь к резервной копии указан в журнале активации.
Скрипт `check-nix.sh` допускает как исходные команды, так и новые.
Для проверки фактического перехода запусти его с флагом `--active`.

## DVK Dark

Цвета взяты из тёмной темы [daniilvdovin.com](https://daniilvdovin.com/).
Home Manager устанавливает [тему Codex](modules/codex-theme/dvk-dark.tmTheme)
и регистрирует [профиль macOS Terminal](modules/codex-theme/dvk-dark.terminal).
При первой регистрации Terminal использует DVK Dark как стартовый профиль
и профиль по умолчанию. Следующие активации сохраняют выбранные пользователем
профили. Codex получает `dvk-dark`, если `tui.theme` ещё не задана.

- Цвета ответов меняются в Codex через `/theme`. Стрелки показывают
  предпросмотр, Enter сохраняет выбор.
- Фон нового окна меняется через **Shell → New Window → имя профиля**.
  Чтобы изменить профиль по умолчанию, открой **Terminal → Settings →
  Profiles**, выбери профиль и нажми **Default**.
- Шесть цветов полосы этапов с сайта идут слева направо по разделителям
  MCP-панели в [dvk-statusline](scripts/native/src/cmd/dvk-statusline/render.go).
  Подсветка темы Codex использует те же акценты для кода, меню и диффов.
  Графитовый фон окна задаёт профиль Terminal.

Применение из `~/dotfiles` — `nh darwin switch .`.

## Контекст и память Codex

Команды `codex` и `codex-all` запускаются с GPT‑6.2 Sol.
Общие настройки в [codex.nix](modules/codex.nix) задают окно 872 000 токенов,
порог автосжатия 780 000 и штатный для Sol лимит 10 000 токенов на отдельный
результат инструмента. Длинные логи и диффы можно сохранять в файл и читать
по частям до получения всех данных, нужных для решения и проверки.

Открой Codex из каталога проекта и введи `$start` для восстановления
контекста через проектные инструкции, последний handoff и память проекта.
При обычном запуске хук подставляет следующий шаг и блокеры из handoff
вместе с краткой выборкой по его теме из хроники. Для закрытия используй
`$close-session`. Новый диалог можно открыть через `$start` без переноса
промпта вручную.

Полный [каталог агентов](modules/codex-agents/catalog.md) доступен через
`~/.codex/agent-catalog.md`. Общие инструкции `~/.codex/AGENTS.md` управляются
из [modules/codex-agents/AGENTS.md](modules/codex-agents/AGENTS.md).

## Telegram в Codex

### Общий диалог в TUI, Telegram и ChatGPT на iPhone

Для обычного TUI используй `codex`. Только `codex-all` открывает TUI
с подключением Telegram к общему серверу Codex и при необходимости
запускает Remote Control. Для сохранённого диалога используй `codex-all --resume ID`.

После активации проверь команду:

1. `codex-all --check` проверяет локальные настройки бота и доступность
   Codex и Whisper без обращения к Telegram.
2. Запусти `codex-all` и оставь TUI открытым. Открой «Codex All · <проект>»
   на уже сопряжённом iPhone и отправь короткое сообщение. Оно должно
   появиться в TUI. При `--resume` ищи диалог по прежнему названию.
3. Напиши боту в личный чат. Сообщение и ответ должны появиться в этом
   же TUI. Команда `/history` покажет до шести недавних текстовых сообщений,
   включая сообщения с iPhone. История отправляется только по запросу.
   Вызовы инструментов и вывод команд в неё не входят.

Подтверждения действий в общем режиме доступны в TUI и ChatGPT Remote.
Выход из TUI отключает Telegram-мост. Общий сервер Codex продолжает работать.

ChatGPT Desktop на том же Mac в локальном режиме запускает отдельный сервер.
Подключение Desktop к этому диалогу через `codex-all` пока не поддерживается.
Будущий клиент KB сможет читать историю и ставить сообщения в очередь через
App Server по тому же ID. Такого клиента здесь пока нет.

### Настройки и блокировка моста

Используются существующие `~/.claude/channels/telegram/.env`,
`access.json` и `transcribe.sh`. Бот принимает сообщения одного владельца
из личного чата и расшифровывает голосовые локально. Если `codex-all`
сообщает о занятости, команда `lsof -nP ~/.codex/channels/telegram/listener.lock`
покажет процесс, открывший блокировку. Журнал находится в
`~/.codex/channels/telegram/terminal.log`.

ponytail: бот привязан к диалогу, выбранному при запуске. После `/new`
или переключения диалога перезапусти команду с нужным ID. Чтобы бот
следовал за интерфейсом автоматически, потребуется отслеживать
активный диалог клиента Codex.

ponytail: мост отмечает входящее сообщение до запуска обработки, чтобы
после перезапуска оно не выполнилось дважды. Если прервать мост сразу
после получения сообщения, его нужно отправить повторно. Для
возобновления с места остановки потребуется хранить состояние хода
и отправки ответа.


## Playwright в Codex

Для Bidzaar в модуле Codex объявлен сервер `playwright-bidzaar` с отдельным
постоянным профилем. При ошибке занятого профиля выбирайте этот сервер в
свежей сессии Codex. Для нескольких одновременно работающих авторизованных
браузеров каждому процессу нужна своя директория `--user-data-dir`.

Проверка регистрации — `codex mcp get playwright-bidzaar --json`.
Проверка браузера — открыть `https://bidzaar.com/` через этот сервер.
Если Chrome завершается при `bootstrap_check_in`, повторите проверку
из Codex, запущенного в обычном macOS Terminal.

## Инструменты и журнал Codex

[modules/codex-tools.nix](modules/codex-tools.nix) — источник настроек локальных MCP,
состояния перечисленных плагинов и правил вызовов. Здесь же можно задать `[apps]` по ID
подключения, когда клиент поддерживает эту настройку. Пакеты и права аккаунтов GitHub
и других подключений остаются в настройках самого сервиса. Версионные параметры
`node_repl` генерирует приложение, а назначение сервера описано здесь.

После сборки Nix Home Manager объединяет настройки с `~/.codex/config.toml`.
Для явно отключённого плагина укажи `enabled = false`. Наличие пакета и настроек
подключения само по себе прав не выдаёт. Список правил для чтения —
`~/.codex/tool-policy.json`, журнал вызовов — `~/.codex/tool-audit.jsonl`.

```sh
tail -n 10 ~/.codex/tool-audit.jsonl | jq
```

Хук после выполнения пишет время, инструмент, назначение из правил, разрешённые
значения и имена остальных параметров. Тело PR, команды shell и содержимое файлов
в журнал не копируются. Перед внешним действием Codex поясняет цель, адресата и
передаваемые данные. Параметры отдельного вызова видны через **Show details**.

В журнале `known_tool` показывает, распознано ли имя инструмента каталогом.
Разрешениями управляет штатный профиль Codex. Профили делегирования установлены
как `~/.codex/<имя>.config.toml`. При переносе старых настроек исходный TOML
сохраняется в `~/.codex/config.before-profiles.*`. Локальная модель сохраняется,
права управляемых профилей задаёт Nix. Для выбора профиля запускай
`codex --profile <имя>`.

ponytail: журнал охватывает вызовы, для которых клиент передаёт `PostToolUse`.
Чтобы покрыть остальные, нужен штатный источник событий соответствующего клиента.

## License

[MIT](LICENSE)
