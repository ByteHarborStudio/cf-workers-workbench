package workbench

type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Session struct {
	Accounts []Account `json:"accounts"`
	Account  *Account  `json:"account"`
	Revision uint64    `json:"revision"`
}
type Worker struct {
	Name     string `json:"name"`
	Modified string `json:"modified"`
}
type WorkerList struct {
	Items    []Worker `json:"items"`
	Complete bool     `json:"complete"`
}
type Version struct {
	ID      string `json:"id"`
	Created string `json:"created"`
	Source  string `json:"source"`
}
type KV struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
type KVList struct {
	Items    []KV `json:"items"`
	Complete bool `json:"complete"`
}
type DeploymentVersion struct {
	ID         string   `json:"id"`
	Percentage *float64 `json:"percentage"`
}
type Deployment struct {
	ID       string              `json:"id"`
	Versions []DeploymentVersion `json:"versions"`
}
type Preflight struct {
	Account         string      `json:"account"`
	Name            string      `json:"name"`
	Exists          bool        `json:"exists"`
	ListingComplete bool        `json:"listing_complete"`
	Deployment      *Deployment `json:"deployment"`
	Versions        []Version   `json:"versions"`
	CanDeploy       bool        `json:"can_deploy"`
	Blockers        []string    `json:"blockers"`
}
type Event struct {
	ID      int64  `json:"id"`
	At      string `json:"at"`
	Project string `json:"project"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
}

// Journal records non-secret, account-scoped metadata only.
type Journal interface {
	Record(account, project, kind, status string) error
	List(account string) ([]Event, error)
}
