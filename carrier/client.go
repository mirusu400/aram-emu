package carrier

import (
	"github.com/mirusu400/aram-networkd/client"
	"github.com/mirusu400/aram-networkd/protocol"
)

type NetworkSession = client.NetworkSession

func NewNetworkSession(server, number string) (*NetworkSession, error) {
	return client.NewNetworkSession(server, number)
}

func NewHTTPRoutes(spec string) (protocol.HTTPRouteProvider, error) {
	return client.NewHTTPRoutes(spec)
}

func NewRankingExchange(server, number string) (protocol.RankingExchange, error) {
	return client.NewRankingExchange(server, number)
}
