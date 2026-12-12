package cmd

type AuthOperations interface {
	Login(username, password string) (*User, bool, error)
	AddUser(username, password, ip, netmask string) (*User, error)
	FindByUsername(username string) (*User, error)
	FindByIP(ip string) (*User, error)
	DeleteUser(username string) (bool, error)
	UpdateUser(username, password, ip, netmask string) (*User, error)
	ListUsers() ([]User, error)
}

// SessionOperations memutus sesi OpenVPN aktif. Implementasinya
// (api.Management) mengembalikan galat juga untuk user yang tidak tersambung;
// DeleteCommand.NotConnected membedakannya.
type SessionOperations interface {
	Kill(username string) error
}

type CCDOperations interface {
	Create(user *User) (bool, error)
	Delete(username string) (bool, error)
}

type User struct {
	ID       int
	Username string
	Password string
	IP       string
	Netmask  string
}
