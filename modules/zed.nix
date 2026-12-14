{
  homeModule =
    { config, ... }:

    {
      programs.zed-editor = {
        enable = true;
        # Бинарь Zed берём готовым из Homebrew-cask "zed", а не собираем из nixpkgs:
        # для aarch64-darwin zed-editor нет в бинарном кэше -> компиляция из исходников ~2ч.
        # package = null отключает сборку/установку пакета, но настройки, расширения и
        # keymaps ниже остаются декларативными (HM пишет ~/.config/zed/*, cask-бинарь их читает).
        package = null;
        extensions = [
          "catppuccin"

          "dockerfile"
          "docker-compose"
          "git-firefly"
          "helm"
          "nix"
          "java"
          "kotlin"
          "html"
          "sql"
          "svelte"
          "vue"
          "toml"
          "golangci-lint"
          "justfile"
          "make"
          "haskell"
          "elixir"
          "gleam"
          "proto"

          # MCP
          "mcp-server-context7"
        ];
        userSettings = {
          theme = {
            mode = "system";
            light = "Ayu Light";
            dark = "Catppuccin Mocha";
          };
          # Match the DVK Dark Terminal.app profile in the integrated terminal.
          theme_overrides."Catppuccin Mocha" = {
            "terminal.background" = "#161618";
            "terminal.ansi.background" = "#161618";
            "terminal.foreground" = "#E6E6E6";
            "terminal.ansi.black" = "#111113";
            "terminal.ansi.bright_black" = "#9A9A9C";
            "terminal.ansi.red" = "#D98A8A";
            "terminal.ansi.bright_red" = "#E07070";
            "terminal.ansi.green" = "#8FC79A";
            "terminal.ansi.bright_green" = "#8FC79A";
            "terminal.ansi.yellow" = "#C9A86A";
            "terminal.ansi.bright_yellow" = "#E8B84A";
            "terminal.ansi.blue" = "#5E8FD0";
            "terminal.ansi.bright_blue" = "#8FB2E3";
            "terminal.ansi.magenta" = "#E08A6B";
            "terminal.ansi.bright_magenta" = "#E8925A";
            "terminal.ansi.cyan" = "#5FB0D8";
            "terminal.ansi.bright_cyan" = "#5FB0D8";
            "terminal.ansi.white" = "#C4C4C6";
            "terminal.ansi.bright_white" = "#E6E6E6";
          };
          icon_theme = "Material Icon Theme";
          telemetry = {
            metrics = false;
          };
          vim_mode = true;
          autosave = "on_focus_change";
          file_types = {
            Helm = [
              "**/templates/**/*.tpl"
              "**/templates/**/*.yaml"
              "**/templates/**/*.yml"
              "**/helmfile.d/**/*.yaml"
              "**/helmfile.d/**/*.yml"
              "**/values*.yaml"
            ];
          };
          lsp = {
            rust-analyzer = {
              binary = {
                path = "/run/current-system/sw/bin/rust-analyzer";
              };
            };
          };
        };
      };
    };
}
