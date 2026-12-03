// Package productconfig shares portable composition defaults between product
// adapters and headless measurement hosts. It has no frontend dependency.
package productconfig

import (
	"errors"
	"log"
	"os"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-emu/carrier"
	"github.com/mirusu400/aram-networkd"
)

func ApplicationFactory() application.Factory {
	factory, _ := ApplicationFactoryWithSession(nil)
	return factory
}

// ApplicationFactoryWithSession shares one negotiated handset between guest
// services and explicit host actions.
func ApplicationFactoryWithSession(embedded *carrier.NetworkSession) (application.Factory, *carrier.NetworkSession) {
	factory := application.NewFactory()
	// The product opts into structurally validated, not cryptographically
	// verified BREW modules. Library consumers remain opted out.
	factory.AllowUntrustedBREW = true
	factory.FrameRunBudget = application.DefaultHandsetRunBudget
	factory.RaptorFrameRunBudget = application.DefaultRaptorFrameRunBudget
	factory.KTFRunBudget = application.DefaultKTFHandsetRunBudget
	session := configureVirtualNetwork(&factory, embedded)
	return factory, session
}

// ConfigureVirtualNetwork installs the virtual carrier and HTTP services for each host.
func ConfigureVirtualNetwork(factory *application.Factory) *carrier.NetworkSession {
	return configureVirtualNetwork(factory, nil)
}

func configureVirtualNetwork(factory *application.Factory, handset *carrier.NetworkSession) *carrier.NetworkSession {
	factory.RaptorNet = networkd.Grant{}
	factory.RankingExchange = nil
	factory.SocketExchange = nil
	factory.CarrierExchange = nil
	if server := os.Getenv("ARAM_NETWORK_SERVER"); server != "" {
		var err error
		handset, err = carrier.NewNetworkSession(server, os.Getenv("ARAM_NETWORK_NUMBER"))
		if err != nil {
			log.Printf("ARAM_NETWORK_SERVER: %v", err)
			factory.RaptorNet = unavailableCarrier{}
			factory.RankingExchange = unavailableRanking
			factory.CarrierExchange = func([]byte) []byte { return nil }
			factory.SocketExchange = func(string, uint16, uint64, []byte, uint64) ([]byte, error) {
				return nil, errors.New("invalid ARAM_NETWORK_SERVER configuration")
			}
		}
	}
	if handset != nil {
		factory.RaptorNet = handset
		factory.RankingExchange = handset.Ranking
		factory.SocketExchange = handset.Socket
		factory.CarrierExchange = handset.Carrier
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
	return handset
}

func unavailableRanking(string, string, []byte) (int32, []byte) { return 503, nil }

// An explicitly configured but unavailable daemon reports the same status for
// both invalid addresses and failed handset lookups.
type unavailableCarrier struct{}

func (unavailableCarrier) Handle(call networkd.Call, _ networkd.Memory) (uint32, bool) {
	if call.IsCarrierRequest() {
		return ^uint32(0), true
	}
	return 0, false
}
