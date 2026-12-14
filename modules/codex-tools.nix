# Источник настроек инструментов Codex для Home Manager.
{ home, lib, pkgs, claudeMcp, secret }:
let
  mcp = import ../scripts/mcp { inherit pkgs; };
  playwrightMcp = args: { command = mcp.playwright; inherit args; };
  authenticatedNodeMcp = name: variable: key: args: {
    command = lib.getExe (pkgs.writeShellScriptBin "codex-mcp-${name}" ''
      set -eu
      ${variable}="$(<${secret key})"
      export ${variable}
      exec ${mcp.${name}} "$@"
    '');
    inherit args;
  };

  context7Headers = pkgs.writeShellScript "codex-context7-headers" ''
    set -eu
    ${lib.getExe pkgs.jq} -nc --rawfile key ${secret "context7_api_key"} \
      '{CONTEXT7_API_KEY: ($key | sub("[\\r\\n]+$"; ""))}'
  '';
  rule = match: purpose: { inherit match purpose; };
  app = name: "^(mcp__codex_apps__${name}__?|codex_apps[.]${name}[.])";
  mcpPurposes = {
    daniil-statusline = "Показать состояние сессии и ветки";
    kb = "Поиск и операции с настроенной базой знаний";
    playwright = "Проверять сайты в отдельном браузерном профиле";
    playwright-visible = "Показывать проверку в видимом отдельном браузере";
    playwright-bidzaar = "Работать с Bidzaar в выделенном браузерном профиле";
    figma-bridge = "Читать данные макетов Figma";
    figma-context = "Получать контекст макета через API Figma";
    context7 = "Искать актуальную документацию библиотек";
    pencil = "Читать и редактировать макеты Pencil";
    subagents = "Делегировать явно указанную часть задачи";
    node_repl = "Выполнять JavaScript для проверок и интерфейсов Codex";
    codex_app = "Работать с интерфейсом настольного Codex";
    codex_tui = "Читать сессии Codex и передавать сообщения";
  };
in
{
  settings = {
    # Состояние из действующего конфига на момент переноса. Чтобы выключить
    # установленный плагин, укажи для него enabled = false.
    plugins = lib.genAttrs [
      "browser@openai-bundled"
      "chrome@openai-bundled"
      "codex-app-tools@openai-bundled"
      "computer-use@openai-bundled"
      "documents@openai-primary-runtime"
      "frontend-design@claude-plugins-official"
      "gopls-lsp@claude-plugins-official"
      "modern-go-guidelines@goland-codex-marketplace"
      "pdf@openai-primary-runtime"
      "presentations@openai-primary-runtime"
      "spreadsheets@openai-primary-runtime"
      "superpowers@openai-curated"
      "template-creator@openai-primary-runtime"
      "typescript-lsp@claude-plugins-official"
      "unified-computer-use@openai-bundled"
      "visualize@openai-bundled"
    ] (_: { enabled = true; }) // lib.genAttrs [
      "codebase-to-course@claude-cowork"
      "finance-log@claude-cowork"
      "finance-tracker@claude-cowork"
      # Telegram connects through the codex-all bridge.
      "telegram@claude-plugins-official"
    ] (_: { enabled = false; });

    # Локальные настройки приложений добавляются по фактическому ID Codex.
    # Авторизацию GitHub и права аккаунта задаёт подключение ChatGPT.
    apps = { };

    mcp_servers = {
      daniil-statusline = {
        command = "${import ../scripts/native { inherit pkgs; }}/bin/dvk-statusline";
        args = [
          "${pkgs.git}/bin/git"
        ];
      };
      kb = {
        inherit (claudeMcp.kb) command args;
      };
      # По умолчанию показывать окно Playwright в отдельном профиле каждой сессии.
      playwright = playwrightMcp [ "--isolated" ];
      # Open the requested URL as the first action for an on-screen demo.
      playwright-visible = playwrightMcp [ "--isolated" ];
      playwright-bidzaar = playwrightMcp [
        "--user-data-dir"
        "${home}/Library/Application Support/Codex/Playwright/bidzaar"
        "--redact-url-params"
        "token"
      ];
      figma-bridge = { command = mcp.figma-bridge; args = [ ]; };
      context7 = {
        url = "https://mcp.context7.com/mcp";
        http_headers_helper = toString context7Headers;
      };
      figma-context = authenticatedNodeMcp "figma-context" "FIGMA_API_KEY" "figma_api_key" [ "--stdio" ];
      pencil = {
        command = "${home}/.pencil/mcp/visual_studio_code/out/mcp-server-darwin-arm64";
        args = [ "--app" "visual_studio_code" ];
      };
      subagents = {
        command = "/usr/bin/env";
        args = [
          "node"
          "${home}/.codex/subagents/codex-subagents-mcp/dist/codex-subagents.mcp.js"
          "--agents-dir"
          "${home}/.codex/subagents/agents"
        ];
      };
    };
  };

  audit = {
    log = "${home}/.codex/tool-audit.jsonl";
    # Журнал сохраняет значения только после проверки формата. Остальные
    # параметры перечисляются по имени. Тексты и исходные результаты не пишутся.
    parameters = {
      repository_full_name = "[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+";
      repo_full_name = "[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+";
      head = "[A-Za-z0-9_.:/-]+";
      base = "[A-Za-z0-9_.:/-]+";
      commit_sha = "[0-9a-f]{7,64}";
      expected_head_sha = "[0-9a-f]{7,64}";
      pr_number = "[0-9]+";
      issue_number = "[0-9]+";
      run_id = "[0-9]+";
      merge_method = "merge|squash|rebase";
      draft = "true|false";
      sandbox_permissions = "use_default|require_escalated";
    };
    rules = [
      (rule "${app "github"}create_pull_request$" "Открыть PR из опубликованной ветки. Заголовок и описание передаются GitHub")
      (rule "${app "github"}merge_pull_request$" "Слить проверенный PR с указанным HEAD")
      (rule "${app "github"}.+$" "Читать и изменять репозиторий, задачи, PR и проверки GitHub")
      (rule "${app "chatgpt_space"}.+$" "Читать и редактировать страницы в ChatGPT Space")
      (rule "${app "codex_document_control"}.+$" "Работать с открытым документом")
      (rule "${app "sites"}.+$" "Создавать и редактировать сайты")
      (rule "${app "pets"}.+$" "Управлять питомцами ChatGPT")
      (rule "${app "plugin_management"}.+$" "Просматривать подключения и их настройки")
      (rule "${app "safety_settings"}.+$" "Работать с настройками безопасности ChatGPT")
      (rule "${app "hotline"}.+$" "Найти местную линию помощи")
      (rule "${app "search_service"}.+$" "Искать информацию в интернете")
      (rule "${app "gmail"}.+$" "Работать с почтой Gmail")
      (rule "${app "finances"}.+$" "Работать с финансовыми данными ChatGPT")
      (rule "${app "wallet"}.+$" "Работать с Wallet")
      (rule "^(Bash|shell_command|exec_command|write_stdin|functions[.]exec)$" "Выполнять команды в рабочей среде")
      (rule "^(apply_patch|Edit|Write|view_image)$" "Изменять файлы или просматривать локальное изображение")
      (rule "^(WebSearch|web|web[.]run|webrun|image_gen.*|clock[._]?.*)$" "Встроенные веб-поиск, изображения и время")
      (rule "^(ComputerUse|mcp__(computer[-_]use|cua_repl|Claude_Browser|claude-in-chrome|remote-devices)__.*|cua_repl[._].*)$" "Работать с разрешённым интерфейсом или браузером")
      (rule "^(tool_search.*|update_plan|request_user_input.*|send_message_to_user.*|list_mcp_.*|read_mcp_resource|spawn_agent|send_input|wait_agent|close_agent|list_agents|collaboration[._]?(spawn_agent|send_message|followup_task|interrupt_agent|list_agents|wait_agent)|create_goal|get_goal|update_goal|functions[.]wait)$" "Управлять ходом задачи, искать инструменты и запрашивать ввод")
    ] ++ lib.mapAttrsToList (name: purpose:
      rule "^mcp__(${name}|${builtins.replaceStrings [ "-" ] [ "_" ] name})__.+$" purpose
    ) mcpPurposes;
  };
}
