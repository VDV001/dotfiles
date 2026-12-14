{ pkgs }:
let
  inherit (pkgs) lib;
  home = "/tmp/mcp-check";
  tools = import ../../modules/codex-tools.nix {
    inherit home pkgs lib;
    claudeMcp = { };
    secret = name: "/unused/${name}";
  };
  c = tools.settings.mcp_servers;
  hm = (import ../../modules/claude.nix).homeModule {
    inherit pkgs lib;
    pkgs-master = pkgs;
    config = {
      home.homeDirectory = home;
      sops.placeholder = {
        context7_api_key = "fixture";
        figma_api_key = "fixture";
      };
    };
  };
  a = hm.programs.claude-code.mcpServers;
  b = (builtins.fromJSON (builtins.unsafeDiscardStringContext hm.sops.templates."mcp.json".content)).mcpServers;
  cmds = import ./. { inherit pkgs; };
in
assert c.playwright.command == cmds.playwright && a.playwright.command == cmds.playwright;
assert c.playwright.args == [ "--isolated" ] && c.playwright-visible == c.playwright;
assert c.playwright-bidzaar.command == cmds.playwright;
assert c.playwright-bidzaar.args == [ "--user-data-dir" "${home}/Library/Application Support/Codex/Playwright/bidzaar" "--redact-url-params" "token" ];
assert c.figma-bridge.command == cmds.figma-bridge && a.figma-bridge.command == cmds.figma-bridge;
assert c.figma-context.args == [ "--stdio" ] && b.figma-context.args == c.figma-context.args;
assert b.figma-context.command == cmds.figma-context;
assert lib.hasPrefix "/nix/store/" c.figma-context.command;
assert !(c ? "21st-magic") && !(b ? "21st-magic") && !(cmds ? magic);
cmds
