package etsi119602

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Well-known LoTE/LoTL scheme type URIs per ETSI TS 119 602 implementation profile.
const (
	// LoTLTypeEU is the scheme type for the EU List of Trusted Lists.
	LoTLTypeEU = "http://uri.etsi.org/19602/LoTLType/EUListOfTrustedLists"

	// LoTETypePIDProviders identifies a PID Providers list.
	LoTETypePIDProviders = "http://uri.etsi.org/19602/LoTEType/EUPIDProvidersList"

	// LoTETypeWalletProviders identifies a Wallet Providers list.
	LoTETypeWalletProviders = "http://uri.etsi.org/19602/LoTEType/EUWalletProvidersList"

	// LoTETypePubEAAProviders identifies a PuB-EAA Providers list.
	LoTETypePubEAAProviders = "http://uri.etsi.org/19602/LoTEType/EUPubEAAProvidersList"

	// LoTETypeWRPACProviders identifies a WRPAC Providers list.
	LoTETypeWRPACProviders = "http://uri.etsi.org/19602/LoTEType/EUWRPACProvidersList"

	// LoTETypeWRPRCProviders identifies a WRPRC Providers list.
	LoTETypeWRPRCProviders = "http://uri.etsi.org/19602/LoTEType/EUWRPRCProvidersList"

	// LoTETypeRegistrarsAndRegisters identifies a Registrars/Registers list.
	LoTETypeRegistrarsAndRegisters = "http://uri.etsi.org/19602/LoTEType/EURegistrarsAndRegistersList"
)

// ListOfTrustedLists is a type alias for ListOfTrustedEntities.
// A LoTL is semantically a LoTE whose LoTEType is a LoTL scheme type
// and whose PointersToOtherLoTE is populated instead of TrustedEntitiesList.
// The JSON schema is identical for both.
type ListOfTrustedLists = ListOfTrustedEntities

// IsLoTLSchemeType returns true if the given scheme type URI identifies
// a List of Trusted Lists rather than a List of Trusted Entities.
func IsLoTLSchemeType(schemeType string) bool {
	return strings.Contains(schemeType, "/LoTLType/")
}

// IsPubEAASchemeType returns true if the LoTE type is the Pub-EAA Providers profile.
// Per ETSI TS 119 602 Annex H, only the Pub-EAA profile uses explicit ServiceStatus
// (notified/withdrawn). All other profiles use implicit trust (presence = trusted).
func IsPubEAASchemeType(schemeType string) bool {
	return schemeType == LoTETypePubEAAProviders
}

// IsLoTL returns true if this LoTE is semantically a List of Trusted Lists.
func (l *ListOfTrustedEntities) IsLoTL() bool {
	return IsLoTLSchemeType(l.ListAndSchemeInformation.LoTEType)
}

// ParseLoTL parses a LoTL from JSON bytes. Since a LoTL uses the same schema
// as a LoTE, this is identical to ParseLoTE.
func ParseLoTL(data []byte) (*ListOfTrustedLists, error) {
	return ParseLoTE(data)
}

// ParseLoTLFromFile loads and parses a LoTL from a JSON file.
func ParseLoTLFromFile(path string) (*ListOfTrustedLists, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read LoTL file %s: %w", path, err)
	}
	return ParseLoTL(data)
}

// MarshalLoTL serializes the LoTL to JSON. Since it uses the same schema as LoTE,
// this wraps in the standard {"LoTE": ...} envelope.
func (l *ListOfTrustedLists) MarshalLoTL() ([]byte, error) {
	return json.Marshal(LoTEDocument{LoTE: *l})
}

// MarshalLoTLIndent serializes the LoTL to indented JSON.
func (l *ListOfTrustedLists) MarshalLoTLIndent() ([]byte, error) {
	return json.MarshalIndent(LoTEDocument{LoTE: *l}, "", "  ")
}

// AnnexSchemeRules holds the StatusDeterminationApproach (clause 6.3.8) and
// SchemeTypeCommunityRules (clause 6.3.9) values that ETSI TS 119 602 V1.1.1
// Annexes D to I fix for each EU LoTE type.
type AnnexSchemeRules struct {
	StatusDeterminationApproach string
	SchemeTypeCommunityRules    string
}

// annexSchemeRules maps each Annex D–I LoTE type to its annex values. The
// URIs are copied verbatim from ETSI TS 119 602 V1.1.1.
var annexSchemeRules = map[string]AnnexSchemeRules{
	// Annex D. The community rules URI is "PIDProviders", not
	// "PIDProvidersList", in the spec.
	LoTETypePIDProviders: {
		StatusDeterminationApproach: "http://uri.etsi.org/19602/PIDProvidersList/StatusDetn/EU",
		SchemeTypeCommunityRules:    "http://uri.etsi.org/19602/PIDProviders/schemerules/EU",
	},
	// Annex E.
	LoTETypeWalletProviders: {
		StatusDeterminationApproach: "http://uri.etsi.org/19602/WalletProvidersList/StatusDetn/EU",
		SchemeTypeCommunityRules:    "http://uri.etsi.org/19602/WalletProvidersList/schemerules/EU",
	},
	// Annex F.
	LoTETypeWRPACProviders: {
		StatusDeterminationApproach: "http://uri.etsi.org/19602/WRPACProvidersList/StatusDetn/EU",
		SchemeTypeCommunityRules:    "http://uri.etsi.org/19602/WRPACProvidersList/schemerules/EU",
	},
	// Annex G.
	LoTETypeWRPRCProviders: {
		// "WRPRCrovidersList" is the spec's own spelling in V1.1.1.
		StatusDeterminationApproach: "http://uri.etsi.org/19602/WRPRCrovidersList/StatusDetn/EU",
		SchemeTypeCommunityRules:    "http://uri.etsi.org/19602/WRPRCProvidersList/schemerules/EU",
	},
	// Annex H.
	LoTETypePubEAAProviders: {
		StatusDeterminationApproach: "http://uri.etsi.org/19602/PubEAAProvidersList/StatusDetn/EU",
		SchemeTypeCommunityRules:    "http://uri.etsi.org/19602/PubEAAProvidersList/schemerules/EU",
	},
	// Annex I.
	LoTETypeRegistrarsAndRegisters: {
		StatusDeterminationApproach: "http://uri.etsi.org/19602/RegistrarsAndRegistersList/StatusDetn/EU",
		SchemeTypeCommunityRules:    "http://uri.etsi.org/19602/RegistrarsAndRegistersList/schemerules/EU",
	},
}

// AnnexSchemeRulesFor returns the Annex D–I values for an EU LoTE type, and
// false when the type has no annex profile.
func AnnexSchemeRulesFor(loteType string) (AnnexSchemeRules, bool) {
	r, ok := annexSchemeRules[loteType]
	return r, ok
}
