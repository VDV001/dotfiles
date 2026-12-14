{ pkgs }:
pkgs.buildGoModule {
  pname = "dvk-native";
  version = "0.1.0";
  src = ./src;
  vendorHash = null;
  env.CGO_ENABLED = "0";
  ldflags = [ "-s" "-w" ];
  preCheck = ''
    mkdir -p ../scripts
    cp ${./scripts/audit_watch.sh} ../scripts/audit_watch.sh
  '';
  postInstall = ''
    for tool in digest watch send guard inbox audit handoff statusline drill streak; do
      test -x "$out/bin/dvk-$tool"
    done
    install -m755 ${./scripts/audit_watch.sh} "$out/bin/audit_watch.sh"
    install -m755 ${./scripts/dvk-job.sh} "$out/bin/dvk-job"
    sed -i "s|^export DVK_BIN=.*|export DVK_BIN=$out/bin|" "$out/bin/dvk-job"
    substituteInPlace "$out/bin/dvk-job" \
      --replace-fail 'export PATH="$DVK_BIN:' 'export PATH="$DVK_BIN:${pkgs.lib.makeBinPath [ pkgs.git pkgs.gh pkgs.jq ]}:'
  '';
}
