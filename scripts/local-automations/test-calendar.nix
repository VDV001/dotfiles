let
  inherit (import ./check.nix) sameTime compare check;
  daily = { Hour = 21; Minute = 0; };
  sunday = daily // { Weekday = 0; };
  base = {
    Label = "com.daniil.digest-cron";
    ProgramArguments = [ "/bin/bash" "/test/claude-cowork/digest/run_digest.sh" ];
    RunAtLoad = false;
    StandardOutPath = "out";
    StandardErrorPath = "err";
    EnvironmentVariables.DIGEST_MODE = "collect";
    StartCalendarInterval = daily;
  };
  job = base // { ProgramArguments = [ "/test/.local/libexec/dvk-job" "digest-cron" ]; enable = true; WorkingDirectory = "/test/claude-cowork"; };
  ok = patch: compare "/test" "digest-cron" base (job // patch) == [];
  tests = {
    nullDefaults = sameTime daily (daily // { Day = null; Month = null; Weekday = null; });
    singleton = sameTime daily [ daily ];
    sunday = sameTime sunday (daily // { Weekday = 7; });
    order = sameTime [ daily sunday ] [ sunday daily ];
    zero = !sameTime daily { Hour = 21; };
    weekday = !sameTime daily sunday;
    duplicate = !sameTime [ daily daily ] daily;
    changed = !sameTime daily { Hour = 20; Minute = 0; };
    invalid = builtins.all (x: !sameTime x x) [ null {} [] { Minute = false; } { Day = 0; } { Hour = 24; } { Year = 2026; } { Hour = null; } ];
    wrongJob = !ok { ProgramArguments = [ "/test/.local/libexec/dvk-job" "audit-watch" ]; };
    switched = compare "/test" "digest-cron" job job == [];
    wrongOld = compare "/test" "digest-cron" (base // { ProgramArguments = [ "/bin/bash" "other" ]; }) job != [];
    baseline = ok {};
    wrongProgram = !ok { Program = "/usr/bin/false"; };
    wrongOldProgram = compare "/test" "digest-cron" (base // { Program = "/usr/bin/false"; }) job != [];
    sameProgram = compare "/test" "digest-cron" (base // { Program = "/bin/bash"; }) job == [];
    collect = !ok { collect = "full"; };
    disabled = !ok { enable = false; };
    trigger = !ok { StartInterval = 600; };
    args = !ok { ProgramArguments = [ "unrelated" ]; };
    missing = (builtins.head (check { home = "/test"; old = "{}"; new = builtins.toJSON { task = job; }; })).errors != [];
  };
  failed = builtins.filter (name: !tests.${name}) (builtins.attrNames tests);
in assert failed == []; tests
