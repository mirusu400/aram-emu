// Package productconfig shares portable composition defaults between product
// adapters and headless measurement hosts. It has no frontend dependency.
package productconfig

import (
	"log"
	"os"

	authd "github.com/mirusu400/aram-authd"
	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-emu/carrier"
)

func ApplicationFactory() application.Factory {
	factory := application.NewFactory()
	// The product opts into structurally validated, not cryptographically
	// verified BREW modules. Library consumers remain opted out.
	factory.AllowUntrustedBREW = true
	factory.FrameRunBudget = application.DefaultHandsetRunBudget
	factory.RaptorFrameRunBudget = application.DefaultRaptorFrameRunBudget
	factory.KTFRunBudget = application.DefaultKTFHandsetRunBudget
	ConfigureVirtualNetwork(&factory)
	return factory
}

// ConfigureVirtualNetwork installs the virtual carrier and HTTP services for each host.
func ConfigureVirtualNetwork(factory *application.Factory) {
	factory.RaptorNet = carrier.AuthdRaptorNet(authd.Grant{})
	factory.RankingExchange = nil
	if server := os.Getenv("ARAM_NETWORK_SERVER"); server != "" {
		session, err := carrier.NewNetworkSession(server, os.Getenv("ARAM_NETWORK_NUMBER"))
		if err != nil {
			log.Printf("ARAM_NETWORK_SERVER: %v", err)
			factory.RankingExchange = unavailableRanking
		} else {
			factory.RaptorNet = carrier.AuthdRaptorNet(session)
			factory.RankingExchange = session.Ranking
		}
	}
	if server := os.Getenv("ARAM_RANKING_SERVER"); server != "" {
		exchange, err := carrier.NewRankingExchange(server, os.Getenv("ARAM_RANKING_NUMBER"))
		if err != nil {
			log.Printf("ARAM_RANKING_SERVER: %v", err)
			exchange = unavailableRanking
		}
		factory.RankingExchange = exchange
	}
	routes, err := carrier.NewHTTPRoutes(os.Getenv("ARAM_HTTP_ROUTES"))
	if err != nil {
		log.Print(err)
	}
	factory.HTTPRoutes = routes
}

func unavailableRanking(string, string, []byte) (int32, []byte) { return 503, nil }
