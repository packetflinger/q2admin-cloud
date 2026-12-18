package backend

import (
	"github.com/packetflinger/q2admind/api/website"
	"net/http"

	"github.com/gorilla/mux"
)

type WebRoutes struct {
	Static           string
	AuthLogin        string
	AuthLogout       string
	AuthGoogle       string
	AuthDiscord      string
	ConnectedServers string
	Dashboard        string
	Index            string
	Privacy          string
	ServerAdd        string
	ServerRemove     string
	Servers          string
	ServerView       string
	ServerEdit       string
	ServerChangeUUID string
	ServerMap        string
	ServerDelegates  string
	ServerMaplist    string
	Terms            string
	Profile          string
	PublicKey        string
	Groups           string
	Group            string
	GroupAction      string
	GroupRuleAdd     string
	Maplists         string
	Maplist          string
	MaplistAction    string
	MaplistOrder     string
	PlayerView       string
	PlayerAction     string
	ServerConsole    string
	ConsoleStream    string
	ConsoleCommand   string
	Search           string
	SearchServer     string
	PlayerSearchView string
	RuleList         string
	RuleView         string
	RuleEdit         string
	RuleAdd          string
	RuleDelete       string
	ServerKeys       string
	RecentPlayer     string
}

type APIRoutes struct {
	MyServers     string
	ServerDetails string
	ServerList    string
	APIKeyList    string
}

var (
	Routes   WebRoutes
	apiRoute APIRoutes
)

func LoadWebsiteRoutes() *mux.Router {
	apiRoute.ServerList = "/api/v1/ListServers"
	apiRoute.APIKeyList = "/api/v1/ListAPIKeys/{UUID}/key/{APIKEY}"

	Routes.PlayerView = "/sv/{ServerUUID}/{ServerName}/player/{ClientNum}"
	Routes.PlayerAction = "/sv/{ServerUUID}/{ServerName}/player/{ClientNum}/action"
	Routes.RuleList = "/sv/{ServerUUID}/{ServerName}/rules"
	Routes.RuleAdd = "/sv/{ServerUUID}/{ServerName}/rules/add"
	Routes.ServerKeys = "/sv/{ServerUUID}/{ServerName}/manage-keys"
	Routes.ServerEdit = "/sv/{ServerUUID}/{ServerName}/edit"
	Routes.ServerConsole = "/sv/{ServerUUID}/{ServerName}/console"
	Routes.ConsoleStream = "/sv/{ServerUUID}/{ServerName}/console/stream"
	Routes.ConsoleCommand = "/sv/{ServerUUID}/{ServerName}/console/command"
	Routes.ServerChangeUUID = "/sv/{ServerUUID}/{ServerName}/change-uuid"
	Routes.ServerView = "/sv/{ServerUUID}/{ServerName}"
	Routes.ServerRemove = "/sv/{ServerUUID}/{ServerName}/delete"
	Routes.ServerMap = "/sv/{ServerUUID}/{ServerName}/map"
	Routes.ServerDelegates = "/sv/{ServerUUID}/{ServerName}/delegates"
	Routes.ServerMaplist = "/sv/{ServerUUID}/{ServerName}/maplist"

	Routes.ServerAdd = "/add-server"
	Routes.ConnectedServers = "/api/GetConnectedServers"
	Routes.AuthDiscord = "/auth/discord"
	Routes.AuthGoogle = "/auth/google"
	Routes.Dashboard = "/dashboard" // redirects to Servers
	Routes.Servers = "/my-servers"
	Routes.RecentPlayer = "/recent-players/{name:.+}" // names can have slashes
	Routes.PlayerSearchView = "/player/{lookup}"
	Routes.Privacy = "/privacy-policy"
	Routes.RuleView = "/rules/{uuid}/view"
	Routes.RuleEdit = "/rules/{uuid}/edit"
	Routes.RuleDelete = "/rules/{uuid}/delete"
	Routes.SearchServer = "/search/{ServerUUID}"
	Routes.Search = "/search"
	Routes.AuthLogin = "/sign-in"
	Routes.AuthLogout = "/sign-out"
	Routes.Static = "/static/"

	Routes.Terms = "/terms-of-use"
	Routes.Profile = "/me"
	Routes.PublicKey = "/public.pem"
	Routes.Groups = "/groups"
	Routes.Group = "/groups/{group}"
	Routes.GroupAction = "/groups/{group}/action"
	Routes.GroupRuleAdd = "/groups/{group}/rules/add"
	Routes.Maplists = "/maplists"
	Routes.Maplist = "/maplists/{maplist}"
	Routes.MaplistAction = "/maplists/{maplist}/action"
	Routes.MaplistOrder = "/maplists/{maplist}/order"
	Routes.Index = "/"

	r := mux.NewRouter()
	r.HandleFunc(Routes.Index, WebsiteHandlerIndex)
	r.HandleFunc(Routes.ServerAdd, WebAddServer)
	r.HandleFunc(Routes.AuthLogin, WebsiteHandlerSignin)
	r.HandleFunc(Routes.AuthLogout, WebSignout)
	r.HandleFunc(Routes.AuthDiscord, ProcessDiscordLogin)
	r.HandleFunc(Routes.AuthGoogle, ProcessGoogleLogin)
	r.HandleFunc(Routes.Dashboard, DashboardRedirect)
	r.HandleFunc(Routes.RecentPlayer, RecentPlayerHandler)
	r.HandleFunc(Routes.ServerRemove, WebDelServer).Methods("POST")
	r.HandleFunc(Routes.ServerView, WebsiteHandlerServerView)
	r.HandleFunc(Routes.ConnectedServers, WebsiteAPIGetConnectedServers)
	r.HandleFunc(Routes.Privacy, PrivacyHandler)
	r.HandleFunc(Routes.Servers, ServersHandler)
	r.HandleFunc(Routes.Terms, TermsHandler)
	r.HandleFunc(Routes.Profile, ProfileHandler).Methods("GET", "POST")
	r.HandleFunc(Routes.PublicKey, PublicKeyHandler).Methods("GET")
	r.HandleFunc(Routes.Groups, GroupsHandler).Methods("GET", "POST")
	r.HandleFunc(Routes.Group, GroupViewHandler)
	r.HandleFunc(Routes.GroupAction, GroupActionHandler).Methods("POST")
	r.HandleFunc(Routes.GroupRuleAdd, GroupRuleAddHandler).Methods("GET", "POST")
	r.HandleFunc(Routes.Maplists, MaplistsHandler).Methods("GET", "POST")
	r.HandleFunc(Routes.Maplist, MaplistViewHandler)
	r.HandleFunc(Routes.MaplistAction, MaplistActionHandler).Methods("POST")
	r.HandleFunc(Routes.MaplistOrder, MaplistOrderHandler).Methods("POST")
	r.HandleFunc(Routes.ServerEdit, WebEditServer).Methods("POST")
	r.HandleFunc(Routes.ServerChangeUUID, ChangeUUIDHandler).Methods("POST")
	r.HandleFunc(Routes.ServerMap, ChangeMapHandler).Methods("POST")
	r.HandleFunc(Routes.ServerDelegates, DelegateHandler).Methods("POST")
	r.HandleFunc(Routes.ServerMaplist, ServerMaplistHandler).Methods("POST")
	r.HandleFunc(Routes.PlayerView, PlayerViewHandler)
	r.HandleFunc(Routes.PlayerAction, PlayerActionHandler).Methods("POST")
	r.HandleFunc(Routes.ServerConsole, ServerConsoleHandler)
	r.HandleFunc(Routes.ConsoleStream, ConsoleStreamHandler)
	r.HandleFunc(Routes.ConsoleCommand, ConsoleCommandHandler).Methods("POST")
	r.HandleFunc(Routes.Search, SearchHandler)
	r.HandleFunc(Routes.SearchServer, ServerSearchHandler)
	r.HandleFunc(Routes.PlayerSearchView, PlayerSearchViewHandler)
	r.HandleFunc(Routes.RuleView, RuleViewHandler)
	r.HandleFunc(Routes.RuleEdit, RuleEditHandler).Methods("GET", "POST")
	r.HandleFunc(Routes.RuleDelete, RuleDeleteHandler).Methods("POST")
	r.HandleFunc(Routes.RuleList, RuleListHandler)
	r.HandleFunc(Routes.RuleAdd, RuleAddHandler).Methods("GET", "POST")
	r.HandleFunc(Routes.ServerKeys, ServerKeysHandler)

	static := http.FileServer(http.FS(website.Files)) // /static/x is static/x in the embedded files
	r.PathPrefix(Routes.Static).Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// revalidate every time so CSS/JS changes show up without a hard refresh
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	}))

	r.HandleFunc(apiRoute.ServerList, APIServerList)
	r.HandleFunc(apiRoute.APIKeyList, APIKeyList)

	return r
}
