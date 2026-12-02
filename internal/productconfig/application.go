// Package productconfig shares portable composition defaults between product
// adapters and headless measurement hosts. It has no frontend dependency.
package productconfig

import (
	"log"
	"os"

	authd "github.com/mirusu400/aram-authd"
	"github.com/mirusu400/aram-core/application"
	shared "github.com/mirusu400/aram-core/runtime"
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
	factory.RaptorNet = carrier.AuthdRaptorNet(authd.Grant{})
	ConfigureVirtualNetwork(&factory)
	return factory
}

// ConfigureVirtualNetwork installs the same optional HTTP services on the
// desktop and libretro factories without changing their execution budgets.
func ConfigureVirtualNetwork(factory *application.Factory) {
	factory.RankingExchange = rankingExchange()
	routes, err := carrier.NewHTTPRoutes(os.Getenv("ARAM_HTTP_ROUTES"))
	if err != nil {
		log.Print(err)
	}
	factory.HTTPRoutes = routes
}

func rankingExchange() shared.RankingExchange {
	exchange, err := carrier.NewRankingExchange(os.Getenv("ARAM_RANKING_SERVER"), os.Getenv("ARAM_RANKING_NUMBER"))
	if err != nil {
		log.Print(err)
		return func(string, string, []byte) (int32, []byte) { return 503, nil }
	}
	return exchange
}
