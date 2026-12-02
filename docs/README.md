# Documentation

The product is `cuttle`: the public repository `neutrospec/cuttle`, the Go
module `github.com/neutrospec/cuttle`, the Homebrew formula, binary, launchd
service, and XDG directories use that name. `squid` was the working name;
homebrew/core already ships a `squid` formula.

1. [Agent operating rules](../AGENTS.md) define the work loop, checkout rules,
   gates, and role ownership.
2. [Lessons](LESSONS.md) records repeated failures and their remedies.
3. [Glossary](GLOSSARY.md) defines the project terms and maps earlier
   wording to them.
4. [Roadmap](ROADMAP.md) states what each milestone must demonstrate.
5. [Design records](design/README.md) explain architecture and contracts.
   Start with [0002](design/0002-proxy-core-and-routing.md).
6. [Research notes](research/README.md) record protocol and client evidence.
7. [Compatibility matrix](COMPATIBILITY.md) tracks outcomes on actual clients.
8. [Quick start](QUICKSTART.md) gives two short setups for new users: a
   laptop that reaches a homelab through a gateway instance, and Remote
   Desktop with Windows App through that chain.
9. [Windows guide](WINDOWS.md) gives the steps to install, run, upgrade,
   and remove cuttle on Windows, and its limits there.
10. [RD Gateway guide](RD_GATEWAY.md) gives the setup of Remote Desktop
    through cuttle: the forward, the RD Gateway, its certificate, the
    client steps, and troubleshooting.
11. [Windows checklist](WINDOWS_CHECKLIST.md) gives the outside tester's
    steps and expected results on Windows.
12. [Tasks](TASKS.md) holds the current status and next action of each change.
13. [Open issues](OPEN_ISSUES.md) tracks significant carry-over work.
14. [Changelog](../CHANGELOG.md) lists the changes and upgrade steps of each
    release.
