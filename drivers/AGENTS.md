# Working on the drivers

These rules hold wherever you run a driver by hand, not only for a change here.

- Run a driver only against a server, emulator or container you started, never a shared or production one. For redis, that is a local `redis-server` or Sentinel.
- The browser driver needs an installed Chrome or Chromium, and no CI job runs it, so check a change to it by hand. It starts headless Chrome with a throwaway profile in `TMPDIR`; never give `chrome_path` or `remote_url` a browser that uses your own profile.
- Check the cli driver only with throwaway repositories under `/tmp`: its commands run as you, with your files and network.
