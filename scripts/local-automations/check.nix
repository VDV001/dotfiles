# Сравниваем декларации Home Manager и plist до первой активации.
let
  inherit (builtins) all attrNames elem getAttr isAttrs isInt isList length map;
  limits = {
    Hour = [ 0 23 ];
    Minute = [ 0 59 ];
    Day = [ 1 31 ];
    Month = [ 1 12 ];
    Weekday = [ 0 7 ];
  };
  normEntry = item:
    if !isAttrs item || !(all (k: limits ? ${k}) (attrNames item)) then null
    else let
      fields = builtins.filter (k: item.${k} != null) (attrNames item);
      valid = k: let n = item.${k}; range = limits.${k}; in
        isInt n && n >= builtins.head range && n <= builtins.elemAt range 1;
      pair = k: { name = k; value = if k == "Weekday" && item.${k} == 7 then 0 else item.${k}; };
    in if fields == [] || !(all valid fields) then null else builtins.listToAttrs (map pair fields);
  normalize = value:
    let rows = map normEntry (if isList value then value else [ value ]);
    in if rows == [] || elem null rows then null
       else builtins.sort builtins.lessThan (map builtins.toJSON rows);
  sameTime = a: b: let lhs = normalize a; in lhs != null && lhs == normalize b;
  compare = home: name: old: raw:
    let
      job = raw.config or raw;
      root = home + "/claude-cowork";
      keys = [ "Label" "RunAtLoad" "StandardErrorPath" "StandardOutPath" ];
      shell = path: [ "/bin/bash" (root + "/" + path) ];
      legacy = {
        digest-cron = shell "digest/run_digest.sh";
        digest-remind = shell "digest/remind.sh";
        digest-catchup = shell "digest/weekly_catchup.sh";
        audit-watch = shell "digest/audit_watch.sh";
        habr-inbox = shell "knowledge-base/_tools/process_habr_inbox.sh";
        skill-guard = [ "/usr/bin/python3" (root + "/_tools/skill_guard.py") "--watch" "--notify" ];
      };
      target = [ (home + "/.local/libexec/dvk-job") name ];
      sameProgram = plist:
        (plist.Program or null) == null ||
        ((plist.ProgramArguments or []) != [] && plist.Program == builtins.head plist.ProgramArguments);
      triggers = [ "StartInterval" "KeepAlive" "WatchPaths" "QueueDirectories" ];
      empty = x: elem x [ null false [] ];
      fail = ok: field: if ok then [] else [ field ];
    in
      fail ((raw.enable or false) && (job.Label or "") == "com.daniil." + name) "enable/Label"
      ++ builtins.filter (k: !(old ? ${k} && job ? ${k} && old.${k} == job.${k} && job.${k} != null)) keys
      ++ fail (sameProgram old && sameProgram job) "Program"
      ++ fail (legacy ? ${name} && (job.ProgramArguments or []) == target
           && elem (old.ProgramArguments or []) [ target legacy.${name} ]) "ProgramArguments"
      ++ fail (sameTime (old.StartCalendarInterval or null) (job.StartCalendarInterval or null))
        ("StartCalendarInterval (plist " + builtins.toJSON (old.StartCalendarInterval or null)
         + ", Nix " + builtins.toJSON (job.StartCalendarInterval or null) + ")")
      ++ fail ((job.WorkingDirectory or "") == root && (old.WorkingDirectory or root) == root) "WorkingDirectory"
      ++ builtins.filter (k: !(empty (old.${k} or null) && empty (job.${k} or null))) triggers
      ++ fail (name != "digest-cron" || ((job.collect or (job.EnvironmentVariables.DIGEST_MODE or null)) == "collect"
           && (old.EnvironmentVariables.DIGEST_MODE or null) == "collect")) "DIGEST_MODE";
  check = { home, old, new }:
    let
      previous = builtins.fromJSON old;
      desired = builtins.fromJSON new;
      names = attrNames (previous // desired);
      errors = n: if previous ? ${n} && desired ? ${n}
        then compare home n previous.${n} desired.${n}
        else [ "лишняя или отсутствующая задача" ];
    in map (name: { inherit name; errors = errors name; }) names;
in { inherit check compare sameTime; }
