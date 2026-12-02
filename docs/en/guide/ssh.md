# SSH and remote files

## Connect a host

1. Open **设置 → 主机** (Settings → Hosts) and add a host or import one from **~/.ssh/config**.
2. Enter the address, port, login, and authentication method. You can also choose a default directory or a host-specific terminal color scheme.
3. Save the profile and open an SSH terminal from the host list or the tab picker. On first connection, verify the server fingerprint before trusting it. Follow any password or multifactor prompts.

![Host editing drawer with a demo profile](/screenshots/ssh-host.webp)

## Files, Git, and forwarding

Open **远程文件** (Remote files) from the SSH terminal menu or the picker. SFTP supports browsing, previews, uploads, downloads, and a transfer queue. The host's File Transfer settings also support FTP and FTPS. Plain FTP sends data unencrypted. Use SFTP or FTPS where the server supports it.

![Demo host's SFTP file list and preview](/screenshots/remote-files.webp)

Open **远程 Git** (Remote Git) for diffs and history on the host. Use **端口转发** (Port forwarding) to manage local, remote, or dynamic SOCKS5 forwarding and start or stop saved rules.
