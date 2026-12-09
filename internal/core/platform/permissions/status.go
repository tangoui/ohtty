package permissions

type Status string

const (
	Unknown      Status = ""
	Undetermined Status = "undetermined"
	Denied       Status = "denied"
	Allowed      Status = "allowed"
	Limited      Status = "limited"
)

type AutomationTarget struct {
	Name, BundleID string
	Status         Status
}

type Snapshot struct {
	Notification, FullDisk, LoginItem Status
	HelperPath                        string
	Automation                        []AutomationTarget
}
