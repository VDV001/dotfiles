{
  homeModule =
    { config, lib, pkgs ? null, ... }:
    let
      root = "${config.home.homeDirectory}/claude-cowork";
      daily = Hour: Minute: { inherit Hour Minute; };
      runner = "${config.home.homeDirectory}/.local/libexec/dvk-job";
      logs = "digest/out/logs";
      # Имена совпадают с прежними plist. Для одной задачи должен оставаться один агент.
      jobs = {
        digest-cron = {
          at = daily 10 3;
          log = "${logs}/launchd";
          env.DIGEST_MODE = "collect";
        };
        habr-inbox = {
          at = daily 10 15;
          log = "knowledge-base/_tools/logs/launchd";
        };
        digest-remind = {
          at = daily 12 0;
          log = "${logs}/remind";
        };
        digest-catchup = {
          at = (daily 11 0) // { Weekday = 0; };
          log = "${logs}/catchup";
        };
        audit-watch = {
          at = daily 21 0;
          log = "${logs}/audit-watch";
        };
        skill-guard = {
          at = daily 21 30;
          log = "${logs}/skill-guard";
        };
      };
    in
    {
      home.activation.preserveLegacyAgents =
        lib.hm.dag.entryBetween [ "setupLaunchAgents" ] [ "linkGeneration" ] ''
          run mkdir -p "${root}/digest/out/logs" "${root}/knowledge-base/_tools/logs"
          if [[ ! -v DRY_RUN ]]; then
            source ${../scripts/local-automations/legacy-agents.sh}
            dvk_prepare_agents ${lib.escapeShellArgs (builtins.attrNames jobs)}
            dvk_arm_rollback
          fi
        '';
      home.activation.finishLegacyAgents = lib.hm.dag.entryAfter [ "setupLaunchAgents" ] ''
        if [[ -n ''${dvk_agent_backup:-} ]]; then
          trap "$dvk_previous_exit" EXIT
        fi
      '';

      home.file.".local/libexec/dvk-job".source = "${import ../scripts/native { inherit pkgs; }}/bin/dvk-job";
      launchd.agents = lib.mapAttrs (name: job: {
        enable = true;
        config = {
          Label = "com.daniil.${name}";
          ProgramArguments = [ runner name ];
          StartCalendarInterval = job.at;
          WorkingDirectory = root;
          StandardOutPath = "${root}/${job.log}.out";
          StandardErrorPath = "${root}/${job.log}.err";
          RunAtLoad = false;
        } // lib.optionalAttrs (job ? env) { EnvironmentVariables = job.env; };
      }) jobs;
    };
}
