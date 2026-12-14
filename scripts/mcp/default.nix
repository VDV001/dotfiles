# Shared by both desktop clients. npm runs only while Nix builds the closure.
{ pkgs }:
let
  cli = name: module: binary:
    let
      packageLock = builtins.fromJSON (builtins.readFile (./. + "/${name}.lock.json"));
      package = packageLock.packages."";
      entry = packageLock.packages."node_modules/${module}";
      executable = "node_modules/${module}/${entry.bin.${binary}}";
      deps = pkgs.importNpmLock.buildNodeModules {
        inherit package packageLock;
        inherit (pkgs) nodejs;
        derivationArgs = {
          version = entry.version;
          postInstall = ''
            test -f "$out/${executable}"
            ${pkgs.nodejs}/bin/node --check "$out/${executable}"
          '';
        };
      };
    in
    assert package.dependencies.${module} == entry.version;
    toString (pkgs.writeShellScript "dvk-mcp-${name}" ''
      export PATH="${pkgs.nodejs}/bin:$PATH"
      exec ${pkgs.nodejs}/bin/node "${deps}/${executable}" "$@"
    '');
in {
  playwright = cli "playwright" "@playwright/mcp" "playwright-mcp";
  figma-bridge = cli "figma-bridge" "@gethopp/figma-mcp-bridge" "figma-mcp-bridge";
  figma-context = cli "figma-context" "figma-developer-mcp" "figma-developer-mcp";
}
