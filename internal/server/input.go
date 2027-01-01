package server

type input struct {
	RemoteIP   string   `json:"-"`
	NoticeIDs  []string `json:"ids"`
	Challenge  string   `json:"challenge_token"`
	Code       string   `json:"code"`
	Method     string   `json:"method"`
	NewOwner   string   `json:"new_owner_user_id"`
	Hours      int      `json:"expires_in_hours"`
	Hashes     []string `json:"sha256_list"`
	Refresh    string   `json:"refresh_token"`
	Client     string   `json:"client_type"`
	DeviceName string   `json:"device_name"`
	Platform   string
	AppVersion *string `json:"app_version"`
	OSVersion  *string `json:"os_version"`
	Model      *string `json:"device_model"`
	Raw        M       `json:"-"`

	Changes                         []delta `json:"changes"`
	Results                         bool    `json:"return_results"`
	Email, Password, Currency, Role string
	Device                          string `json:"device_id"`
	Ledger                          string `json:"ledger_id"`
	Name                            string `json:"ledger_name"`
	Base                            int64  `json:"base_change_id"`
}
