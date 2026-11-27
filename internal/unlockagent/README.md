# Unlock cache integration

Dispatch precisely `unlockagent.Command` to `unlockagent.Run()` in the
application's executable. `Lookup` returns a caller-owned copy or `ErrMiss`;
neither `Lookup` nor `Invalidate` starts the agent. After validating a
candidate passphrase, `Store(path, passphrase, ttl)` starts the agent if needed
and applies the requested TTL to that entry only. The legacy store opcode
retains the 30-minute default; lookup and invalidation also remain compatible
with older agents. A custom TTL is never silently replaced by the default.
If a cached passphrase fails validation, invalidate it and prompt again.
Clear temporary passphrase slices after use. The agent hashes the cleaned
absolute config path without opening it; callers may canonicalize aliases first.

The cache never writes passphrases to files or sends them through argv,
environment, or stdio. On Linux and macOS, it uses OS peer UID checks and a
0700 directory inside a private `XDG_RUNTIME_DIR`, or a per-UID directory in
system temp when that variable is unset, missing, or too long for a Unix socket.
Unsafe permissions or symlinks are rejected. An empty lock file remains to make
startup and stale-socket cleanup exclusive. On Windows, go-winio v0.6.2 rejects
remote clients; the pipe ACL allows the current SID, and the client queries the
pipe server's process token and checks its executable image path. The server
checks each client's process token, too.

This cache is not a security boundary against other processes running as the
same OS user or against privileged users. Clearing byte slices is best effort;
OS paging, hibernation, and external or privileged memory collection are not
prevented. Linux disables agent dumpability and macOS disables regular agent
core dumps; Windows dump policy is managed by the OS. Cache/IPC errors should
not prevent the application from using an interactively supplied passphrase.
