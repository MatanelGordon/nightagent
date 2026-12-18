# Offline Go release

- [x] The release contains both verified Linux Go archives and an offline installer and rebuild entry point
      CHECK: sh .plan/offline-go/gates/check-release.sh
- [x] The toolchain installs and builds NightAgent on the Linux guest with only loopback and empty caches
      CHECK: sh .plan/offline-go/gates/check-vm.sh
