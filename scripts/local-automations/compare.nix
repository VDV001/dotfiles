{ home, old, new }: (import ./check.nix).check { inherit home old new; }
