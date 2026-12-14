{ pkgs }:
pkgs.buildGoModule {
  pname = "dvk-telegram";
  version = "0.1.0";
  src = ./telegram;
  vendorHash = "sha256-LIYnmXs6gbwuVDr0Utny5GY0FCgPKgwjwOzYirQ0MFM=";
  env.CGO_ENABLED = "0";
  nativeCheckInputs = [ pkgs.ffmpeg ];
  ldflags = [ "-s" "-w" ];
}
