{
  homeModule =
    { config, pkgs, lib, ... }:
    let
      telegram = import ../scripts/native/telegram.nix { inherit pkgs; };
      native = import ../scripts/native { inherit pkgs; };
      home = config.home.homeDirectory;
      claudeMcp = config.programs.claude-code.mcpServers;
      secret = name: lib.escapeShellArg config.sops.secrets.${name}.path;

      tools = import ./codex-tools.nix { inherit home lib pkgs claudeMcp secret; };
      toolPolicy = pkgs.writeText "codex-tool-policy.json" (builtins.toJSON tools.audit);
      toolAudit = "${native}/bin/dvk-audit ${toolPolicy}";

      handoff = "${native}/bin/dvk-handoff";
      prStatus = pkgs.writeShellScript "codex-pr-status-hook" ''
        export PATH="${lib.makeBinPath [ pkgs.git pkgs.gh pkgs.jq ]}:$PATH"
        script=${lib.escapeShellArg "${home}/.claude/pr-status/pr-status.sh"}
        if [ -r "$script" ]; then
          exec ${pkgs.bash}/bin/bash "$script" --hook
        fi
      '';

      hook = matcher: command: timeout: [
        {
          inherit matcher;
          hooks = [
            {
              type = "command";
              inherit command timeout;
            }
          ];
        }
      ];

      # Keep the shared skill sources, adapting the two Claude-specific workflows.
      sharedSkills = lib.genAttrs [ "finance-log" "finance-tracker" "watch" "pr-status" ] (
        name: ./claude-skills + "/${name}/SKILL.md"
      );
      canonicalSkills = [ "finance-log" "finance-tracker" "codebase-to-course" ];
      userProfiles = {
        orchestrator = { };
        engineering = { };
        review.default_permissions = "read-guarded";
        read_only.default_permissions = "read-guarded";
        security.approval_policy = "never";
      };
      legacyProfileFields = lib.concatMapStringsSep ", " (name: ".${name}") (lib.attrNames userProfiles);
      deniedPaths = lib.genAttrs [
        "~/.netrc"
        "~/.ssh"
        "~/.gnupg"
        "~/.password-store"
        "~/.local/share/gopass"
        "~/.config/sops"
        "~/.config/sops-nix"
        "~/.config/gh/hosts.yml"
        "~/.config/glab-cli"
      ] (_: "deny");
    in
    {
      home.activation.migrateCodexProfiles =
        lib.hm.dag.entryBetween [ "bootstrapCodexSettings" ] [ "linkGeneration" ] ''
          run ${pkgs.coreutils}/bin/env PATH="${lib.makeBinPath [ pkgs.jaq pkgs.coreutils pkgs.diffutils ]}:$PATH" \
            ${pkgs.bash}/bin/bash ${../scripts/local-automations/codex-profiles.sh} \
            ${pkgs.writeText "codex-profile-defaults.json" (builtins.toJSON userProfiles)}
        '';

      # Codex rejects a legacy sandbox_mode alongside default_permissions.
      # Migrate the old sandbox setting and seed the theme before the mutable merge.
      home.activation.bootstrapCodexSettings =
        lib.hm.dag.entryBetween [ "codexMutableSettings" ] [ "linkGeneration" ] (
          lib.hm.generators.mkImpureConfigMerger {
            inherit pkgs;
            format = "toml";
            empty = "{}";
            path = "${home}/.codex/config.toml";
            staticSettings = pkgs.writeText "codex-sandbox-migration.toml" "";
            mode = "600";
            jqOperation = ''
              $dynamic | if .sandbox_mode == "workspace-write" and (has("sandbox_workspace_write") | not)
              then del(.sandbox_mode)
              elif has("sandbox_mode") or has("sandbox_workspace_write")
              then error("Review the legacy Codex sandbox settings before enabling workspace-guarded.")
              else . end | .tui //= {} | .tui.theme //= "dvk-dark"
              | del(.profile)
              | if .mcp_servers != null then del(.mcp_servers["21st-magic"]) else . end
              | .profiles |= ((. // {}) | del(${legacyProfileFields}))
              | if .profiles == {} then del(.profiles) else . end
            '';
          }
        );

      home.file = {
        ".codex/tool-policy.json".source = toolPolicy;
        ".codex/agent-catalog.md".source = ./codex-agents/catalog.md;
        ".codex/AGENTS.md".source = ./codex-agents/AGENTS.md;
        ".codex/themes/dvk-dark.tmTheme".source = ./codex-theme/dvk-dark.tmTheme;
      };

      home.activation.installDvkTerminalProfile = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
        run /bin/bash ${../scripts/native/scripts/install-terminal-profile.sh} \
          ${./codex-theme/dvk-dark.terminal} ${lib.escapeShellArg "${home}/Library/Preferences/com.apple.Terminal.plist"}
      '';

      home.packages = [
        native
        (pkgs.writeShellApplication {
          name = "codex-all";
          runtimeInputs = [
            config.programs.codex.package
            pkgs.ffmpeg
          ];
          text = ''
            export DVK_TRANSCRIBE=${../scripts/native/scripts/transcribe.sh}
            exec ${telegram}/bin/dvk-telegram --shared-daemon "$@"
          '';
        })
      ];

      programs.codex = {
        enable = true;
        enableMcpIntegration = true;
        mutableSettings = true;
        settings = {
          model = "gpt-6.2-sol";
          model_context_window = 872000;
          model_auto_compact_token_limit = 780000;
          tool_output_token_limit = 10000;

          default_permissions = "workspace-guarded";
          approval_policy = "on-request";
          approvals_reviewer = "auto_review";

          permissions.workspace-guarded = {
            extends = ":workspace";
            filesystem = deniedPaths;
          };
          permissions.read-guarded = {
            extends = ":read-only";
            filesystem = deniedPaths;
          };
          skills.config = lib.concatMap (name: [
            { inherit name; enabled = false; }
            { path = "${home}/.codex/skills/${name}/SKILL.md"; enabled = true; }
          ]) canonicalSkills;

          features.hooks = true;
          features.memories = true;
          features.tui_extensions_statusline = true;
          tui = {
            status_line_provider = {
              server = "daniil-statusline";
              tool = "statusline";
            };
            status_line = [
              "model-with-reasoning"
              "profile"
              "git-branch"
              "branch-changes"
              "total-input-tokens"
              "total-output-tokens"
              "estimated-thread-cost"
              "five-hour-limit"
              "weekly-limit"
              "context-used"
              "approval-mode"
            ];
          };

          developer_instructions = ''
            Общайся с Даниилом по-русски и проверяй результат воспроизводимыми командами.
            Для браузерных проверок по умолчанию используй playwright-visible и показывай
            результат в видимом окне. Учитывай явно выбранный пользователем браузер
            и выделенный профиль playwright-bidzaar для Bidzaar.
            Перед нетривиальной реализацией проследи текущий поток и проверь, можно ли
            переиспользовать код, стандартную библиотеку или возможности платформы.
            Осознанные упрощения помечай ponytail: с пределом и путём развития.
            При правках Go учитывай версию из go.mod и применяй modern-go-guidelines.
            Если проект явно требует TDD, DDD или Clean Architecture, соблюдай его
            гейты и подтверждай результат проверками.
            Не удаляй файлы без явного запроса и не пушь напрямую в main/master.
            При открытии проекта используй следующий шаг из SessionStart.
            Сводка handoff служит указателем. Читай исходные разделы, если они
            влияют на решение или проверку результата.
            Начинай с целевого поиска по логам, диффам и данным. Если вывод
            обрезан или доказательств недостаточно, дочитай нужные части из
            исходника. Длинный вывод сохраняй в файл и читай фрагментами.
            В конце длинной сессии запиши следующий конкретный шаг и что не сработало.
            Перед вызовом внешнего инструмента кратко назови сервис, цель, адресат
            и данные, которые уйдут. Связанные чтения можно объединить в одно пояснение.
            Токены, пароли и полный текст приватных документов в пояснения не включай.
            Правила и назначение инструментов описаны в ~/.codex/tool-policy.json.
          '';
        } // tools.settings;

        hooks = {
          SessionStart = hook "" handoff 10;
          Stop = hook "" handoff 10;
          PostToolUse = hook "" toolAudit 10 ++ hook "Bash" (toString prStatus) 60;
        };

        skills = sharedSkills // {
          start = ./codex-skills/start/SKILL.md;
          morning-digest = ./codex-skills/morning-digest/SKILL.md;
          codebase-to-course = ./claude-skills/codebase-to-course;
          next = builtins.replaceStrings
            [ "one `AskUserQuestion` call**, `multiSelect: true`" ]
            [ "one structured choice request** when Codex exposes a user-input tool for this turn. Otherwise list the choices as numbered options and ask for a selection" ]
            (builtins.readFile ./claude-skills/next/SKILL.md);
          close-session = builtins.replaceStrings
            [
              "write a handoff draft and a next-session prompt"
              "the project's `CLAUDE.md`"
              "at the path given in the system prompt (`memory/`)"
              "Write to `outputs/YYYY-MM-DD_next-session-prompt.md`. It is pasted into a\nfresh session, so it must stand alone: state on entry, the open items with the\ncost of getting each wrong, candidate first steps, and the rules this session\nlearned the hard way. Keep it scannable — a table beats prose for open items."
              "Write it to the project's `.claude/handoffs/YYYY-MM-DD_<тема>.md` — the Stop\nhook requires it there and the SessionStart hook reads the latest one back."
            ]
            [
              "write a handoff for reopening with $start"
              "the project's `AGENTS.md` (or its existing project guidance)"
              "at the active Codex memory path, if exposed and writable"
              "Use the handoff above for opening the next session with `$start`. If the user explicitly requests a standalone prompt, write it to `outputs/YYYY-MM-DD_next-session-prompt.md`."
              "Write it to `.claude/handoffs/YYYY-MM-DD_<тема>.md`, or to `outputs/YYYY-MM-DD_<тема>_handoff.md` if handoffs is read-only. Use the three headings recognized by the Stop hook: `## Сделано`, `## НЕ сработало`, and `## Следующий шаг`."
            ]
            (builtins.readFile ./claude-skills/close-session/SKILL.md);
        };
      };
    };
}
