package model

import "testing"

func TestFileTransferConfiguration(t *testing.T) {
	host := SSHHost{ID: "test", Name: "Test", Host: "ssh.example", User: "dev", Port: 22, Auth: "agent"}
	if config := host.TransferConfig(); !config.Enabled || config.Protocol != "sftp" {
		t.Fatalf("legacy transfer config = %+v", config)
	}
	host.FileTransfer = &FileTransferConfig{}
	if host.TransferConfig().Enabled {
		t.Fatal("explicitly disabled transfer became enabled")
	}
	host = SSHHost{ID: "test", Name: "FTP", FileTransfer: &FileTransferConfig{Enabled: true, Protocol: "ftp", Host: "ftp.example", User: "dev", Port: 21}}
	if host.HasSSH() || host.Validate() != nil {
		t.Fatalf("invalid FTP-only host: %v", host.Validate())
	}
	host.FileTransfer.UseSSH = true
	if host.Validate() == nil {
		t.Fatal("accepted SSH tunnel without SSH configuration")
	}
}
