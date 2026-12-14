package setup

import (
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
)

// Modes of the caller socket: the group aeat, or every user when lever 1
// is off.
const (
	socketModeGroup = "0660"
	socketModeAll   = "0666"
	socketModeAdmin = "0600"
)

// hardening is the sandbox of the broker service.
var hardening = []string{
	"NoNewPrivileges=yes",
	"ProtectSystem=strict",
	"ProtectHome=yes",
	"PrivateTmp=yes",
	privateDevices,
	"PrivateIPC=yes",
	"ProtectKernelTunables=yes",
	"ProtectKernelModules=yes",
	"ProtectKernelLogs=yes",
	"ProtectControlGroups=yes",
	"ProtectClock=yes",
	"ProtectHostname=yes",
	"ProtectProc=invisible",
	"ProcSubset=pid",
	"RestrictNamespaces=yes",
	"RestrictRealtime=yes",
	"RestrictSUIDSGID=yes",
	"LockPersonality=yes",
	"MemoryDenyWriteExecute=yes",
	"SystemCallArchitectures=native",
	"SystemCallFilter=@system-service",
	"SystemCallFilter=~@privileged @resources",
	"SystemCallErrorNumber=EPERM",
	"CapabilityBoundingSet=",
	"AmbientCapabilities=",
	"DevicePolicy=closed",
	"KeyringMode=private",
	"RemoveIPC=yes",
	"UMask=0077",
	"LimitCORE=0",
	"MemorySwapMax=0",
	"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
}

// privateDevices hides every device from a broker that does not need the
// TPM. A broker with the key in the TPM opens TPMNode as TPMGroup instead,
// and DevicePolicy=closed still allows no other device.
const privateDevices = "PrivateDevices=yes"

// unitSet is what the units depend on.
type unitSet struct {
	allUsers bool
	network  bool // a dedicated device: TLS key and network listener
	tpmKey   bool // the key is in the TPM: the key file, and the TPM device
	keyAuth  bool // the TPM auth value is a credential: agent approval
}

func (u unitSet) service() string {
	var b strings.Builder
	line := func(s ...string) {
		for _, l := range s {
			b.WriteString(l + "\n")
		}
	}
	line("# Installed by aeat setup. sudo aeat uninstall removes it.",
		"[Unit]",
		"Description=aeat broker: keeps the AEAT certificate and answers its callers",
		"Requires="+SocketUnit+" "+AdminSocketUnit,
		"After="+SocketUnit+" "+AdminSocketUnit)
	if u.network {
		line("Wants=network-online.target", "After=network-online.target")
	}
	line("",
		"[Service]",
		"Type=exec",
		"ExecStart="+BinaryPath+" broker run --config "+ConfigPath,
		"ExecReload=/bin/kill -HUP $MAINPID",
		"Sockets="+SocketUnit+" "+AdminSocketUnit,
		"Restart=on-failure",
		"RestartSec=5",
		"DynamicUser=yes",
		"StateDirectory="+filepath.Base(StateDir),
		"StateDirectoryMode=0700")
	if u.tpmKey {
		line("LoadCredential=" + broker.KeyCredential + ":" + KeyPath)
		if u.keyAuth {
			line("LoadCredentialEncrypted=" + KeyAuthCredential)
		}
	} else {
		line("LoadCredentialEncrypted=" + CertCredential)
	}
	if u.network {
		line("LoadCredentialEncrypted=" + TLSCredential)
	}
	for _, h := range hardening {
		if h != privateDevices || !u.tpmKey {
			line(h)
		}
	}
	if u.tpmKey {
		line("SupplementaryGroups="+TPMGroup, "DeviceAllow="+TPMNode+" rw")
	}
	line("", "[Install]", "WantedBy=multi-user.target")
	return b.String()
}

func socketUnit(path, fdName, mode, description string) string {
	return "# Installed by aeat setup. sudo aeat uninstall removes it.\n" +
		"[Unit]\n" +
		"Description=" + description + "\n" +
		"\n" +
		"[Socket]\n" +
		"ListenStream=" + path + "\n" +
		"FileDescriptorName=" + fdName + "\n" +
		"SocketUser=root\n" +
		"SocketGroup=" + GroupName + "\n" +
		"SocketMode=" + mode + "\n" +
		"DirectoryMode=0755\n" +
		"RemoveOnStop=yes\n" +
		"Service=" + ServiceUnit + "\n" +
		"\n" +
		"[Install]\n" +
		"WantedBy=sockets.target\n"
}

func (u unitSet) socket() string {
	mode := socketModeGroup
	if u.allUsers {
		mode = socketModeAll
	}
	return socketUnit(config.DefaultSocket, broker.FDNameBroker, mode, "aeat broker: socket of the callers")
}

func (u unitSet) adminSocket() string {
	return socketUnit(config.DefaultAdminSocket, broker.FDNameAdmin, socketModeAdmin, "aeat broker: socket of root")
}

// files of the units, by name.
func (u unitSet) files() []unitFile {
	return []unitFile{
		{SocketUnit, u.socket()},
		{AdminSocketUnit, u.adminSocket()},
		{ServiceUnit, u.service()},
	}
}

type unitFile struct{ name, content string }

// unitNames in the order systemctl takes them.
var unitNames = []string{SocketUnit, AdminSocketUnit, ServiceUnit}
