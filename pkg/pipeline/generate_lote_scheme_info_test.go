package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirosfoundation/g119612/pkg/etsi119602"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// generateLoTEFromScheme writes schemeYAML to a fresh directory, runs
// generate-lote on it and returns the LoTE together with its JSON
// ListAndSchemeInformation object and its XML encoding.
func generateLoTEFromScheme(t *testing.T, schemeYAML string) (*etsi119602.ListOfTrustedEntities, map[string]any, string) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scheme.yaml"), []byte(schemeYAML), 0600))

	ctx, err := GenerateLoTE(nil, NewContext(), dir)
	require.NoError(t, err)
	lotes := ctx.GetLoTEs()
	require.Len(t, lotes, 1)
	lote := lotes[0]

	jsonData, err := lote.MarshalIndent()
	require.NoError(t, err)
	var doc struct {
		LoTE struct {
			ListAndSchemeInformation map[string]any `json:"ListAndSchemeInformation"`
		} `json:"LoTE"`
	}
	require.NoError(t, json.Unmarshal(jsonData, &doc))

	xmlData, err := lote.EncodeXML()
	require.NoError(t, err)

	return lote, doc.LoTE.ListAndSchemeInformation, string(xmlData)
}

// assertOnlyXMLLangAttributes fails if the document has a language attribute
// outside the XML namespace.
func assertOnlyXMLLangAttributes(t *testing.T, xmlDoc string) {
	t.Helper()
	assert.Contains(t, xmlDoc, ` xml:lang="`)
	assert.NotContains(t, xmlDoc, ` lang="`)
}

const schemeInfoBaseYAML = `operatorNames:
  - language: en
    value: "Test Operator"
territory: SE
sequenceNumber: 3
`

func TestGenerateLoTE_SchemeInfoFieldsReachJSONAndXML(t *testing.T) {
	schemeYAML := schemeInfoBaseYAML + `schemeType: "http://example.com/lote"
schemeOperatorAddress:
  language: sv
  postal:
    streetAddress: "Storgatan 1"
    locality: "Stockholm"
    postalCode: "111 22"
    countryName: "SE"
  electronic:
    - "mailto:operator@example.com"
    - "https://operator.example.com"
schemeInformationURI:
  - language: en
    value: "https://operator.example.com/scheme"
  - language: sv
    value: "https://operator.example.com/sv/scheme"
statusDeterminationApproach: "https://operator.example.com/status-determination"
schemeTypeCommunityRules:
  - language: en
    value: "https://operator.example.com/rules"
policyOrLegalNotice:
  policies:
    - language: en
      value: "https://operator.example.com/policy"
distributionPoints:
  - "https://operator.example.com/list.json"
`
	_, si, xmlDoc := generateLoTEFromScheme(t, schemeYAML)

	// JSON
	addr, ok := si["SchemeOperatorAddress"].(map[string]any)
	require.True(t, ok, "SchemeOperatorAddress missing from JSON: %v", si)
	postal := addr["SchemeOperatorPostalAddress"].([]any)
	require.Len(t, postal, 1)
	assert.Equal(t, map[string]any{
		"lang":          "sv",
		"StreetAddress": "Storgatan 1",
		"Locality":      "Stockholm",
		"PostalCode":    "111 22",
		"Country":       "SE",
	}, postal[0])
	assert.Equal(t, []any{
		map[string]any{"lang": "sv", "uriValue": "mailto:operator@example.com"},
		map[string]any{"lang": "sv", "uriValue": "https://operator.example.com"},
	}, addr["SchemeOperatorElectronicAddress"])
	assert.Equal(t, []any{
		map[string]any{"lang": "en", "uriValue": "https://operator.example.com/scheme"},
		map[string]any{"lang": "sv", "uriValue": "https://operator.example.com/sv/scheme"},
	}, si["SchemeInformationURI"])
	assert.Equal(t, "https://operator.example.com/status-determination", si["StatusDeterminationApproach"])
	assert.Equal(t, []any{
		map[string]any{"lang": "en", "uriValue": "https://operator.example.com/rules"},
	}, si["SchemeTypeCommunityRules"])
	assert.Equal(t, []any{
		map[string]any{"LoTEPolicy": map[string]any{"lang": "en", "uriValue": "https://operator.example.com/policy"}},
	}, si["PolicyOrLegalNotice"])
	assert.Equal(t, []any{"https://operator.example.com/list.json"}, si["DistributionPoints"])

	// XML: every element is written ...
	for _, elem := range []string{
		"<SchemeOperatorAddress>", "<PostalAddresses>", "<ElectronicAddress>",
		"<SchemeInformationURI>", "<StatusDeterminationApproach>",
		"<SchemeTypeCommunityRules>", "<PolicyOrLegalNotice>", "<DistributionPoints>",
	} {
		assert.Contains(t, xmlDoc, elem)
	}
	// Languages are xml:lang attributes, as the XSD requires.
	assert.Contains(t, xmlDoc, `<PostalAddress xml:lang="sv">`)
	assert.Contains(t, xmlDoc, `<URI xml:lang="sv">mailto:operator@example.com</URI>`)
	assert.Contains(t, xmlDoc, `<URI xml:lang="en">https://operator.example.com/rules</URI>`)
	assert.Contains(t, xmlDoc, `<LoTEPolicy xml:lang="en">https://operator.example.com/policy</LoTEPolicy>`)
	assertOnlyXMLLangAttributes(t, xmlDoc)
	// ... and reads back to the same values.
	parsed, err := etsi119602.ParseLoTEXML([]byte(xmlDoc))
	require.NoError(t, err)
	psi := parsed.ListAndSchemeInformation
	require.NotNil(t, psi.SchemeOperatorAddress)
	assert.Equal(t, []etsi119602.PostalAddress{{
		Lang: "sv", StreetAddress: "Storgatan 1", Locality: "Stockholm", PostalCode: "111 22", Country: "SE",
	}}, psi.SchemeOperatorAddress.SchemeOperatorPostalAddress)
	assert.Equal(t, []etsi119602.NonEmptyMultiLangURI{
		{Lang: "sv", URIValue: "mailto:operator@example.com"},
		{Lang: "sv", URIValue: "https://operator.example.com"},
	}, psi.SchemeOperatorAddress.SchemeOperatorElectronicAddress)
	assert.Equal(t, []etsi119602.NonEmptyMultiLangURI{
		{Lang: "en", URIValue: "https://operator.example.com/scheme"},
		{Lang: "sv", URIValue: "https://operator.example.com/sv/scheme"},
	}, psi.SchemeInformationURI)
	assert.Equal(t, "https://operator.example.com/status-determination", psi.StatusDeterminationApproach)
	assert.Equal(t, []etsi119602.NonEmptyMultiLangURI{
		{Lang: "en", URIValue: "https://operator.example.com/rules"},
	}, psi.SchemeTypeCommunityRules)
	require.Len(t, psi.PolicyOrLegalNotice, 1)
	assert.Equal(t, &etsi119602.NonEmptyMultiLangURI{Lang: "en", URIValue: "https://operator.example.com/policy"},
		psi.PolicyOrLegalNotice[0].LoTEPolicy)
	assert.Equal(t, []string{"https://operator.example.com/list.json"}, psi.DistributionPoints)
}

func TestGenerateLoTE_SchemeOperatorAddressDefaultsToEnglish(t *testing.T) {
	schemeYAML := schemeInfoBaseYAML + `schemeType: "http://example.com/lote"
schemeOperatorAddress:
  postal:
    streetAddress: "Storgatan 1"
    locality: "Stockholm"
    countryName: "SE"
  electronic:
    - "mailto:operator@example.com"
`
	lote, _, _ := generateLoTEFromScheme(t, schemeYAML)
	addr := lote.ListAndSchemeInformation.SchemeOperatorAddress
	require.NotNil(t, addr)
	assert.Equal(t, "en", addr.SchemeOperatorPostalAddress[0].Lang)
	assert.Equal(t, "en", addr.SchemeOperatorElectronicAddress[0].Lang)
}

func TestGenerateLoTE_LegalNoticesReachJSONAndXML(t *testing.T) {
	schemeYAML := schemeInfoBaseYAML + `schemeType: "http://example.com/lote"
policyOrLegalNotice:
  legalNotices:
    - language: en
      value: "This list is operated under the test scheme."
    - language: sv
      value: "Listan drivs enligt testschemat."
`
	_, si, xmlDoc := generateLoTEFromScheme(t, schemeYAML)

	assert.Equal(t, []any{
		map[string]any{"LoTELegalNotice": "This list is operated under the test scheme."},
		map[string]any{"LoTELegalNotice": "Listan drivs enligt testschemat."},
	}, si["PolicyOrLegalNotice"])

	assert.Contains(t, xmlDoc, `<LoTELegalNotice xml:lang="sv">Listan drivs enligt testschemat.</LoTELegalNotice>`)
	assertOnlyXMLLangAttributes(t, xmlDoc)

	parsed, err := etsi119602.ParseLoTEXML([]byte(xmlDoc))
	require.NoError(t, err)
	assert.Equal(t, []etsi119602.PolicyOrLegalNoticeItem{
		{LoTELegalNotice: "This list is operated under the test scheme.", LoTELegalNoticeLang: "en"},
		{LoTELegalNotice: "Listan drivs enligt testschemat.", LoTELegalNoticeLang: "sv"},
	}, parsed.ListAndSchemeInformation.PolicyOrLegalNotice)
}

func TestGenerateLoTE_PolicyAndLegalNoticeBothRefused(t *testing.T) {
	dir := t.TempDir()
	schemeYAML := schemeInfoBaseYAML + `schemeType: "http://example.com/lote"
policyOrLegalNotice:
  policies:
    - language: en
      value: "https://operator.example.com/policy"
  legalNotices:
    - language: en
      value: "Notice"
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scheme.yaml"), []byte(schemeYAML), 0600))
	_, err := GenerateLoTE(nil, NewContext(), dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not both")
}

// The expected URIs are copied from the ETSI TS 119 602 V1.1.1 annex tables,
// independently of the production table.
func TestGenerateLoTE_AnnexDefaults(t *testing.T) {
	tests := []struct {
		annex, loteType, statusDetn, communityRules string
	}{
		{"D", etsi119602.LoTETypePIDProviders,
			"http://uri.etsi.org/19602/PIDProvidersList/StatusDetn/EU",
			"http://uri.etsi.org/19602/PIDProviders/schemerules/EU"},
		{"E", etsi119602.LoTETypeWalletProviders,
			"http://uri.etsi.org/19602/WalletProvidersList/StatusDetn/EU",
			"http://uri.etsi.org/19602/WalletProvidersList/schemerules/EU"},
		{"F", etsi119602.LoTETypeWRPACProviders,
			"http://uri.etsi.org/19602/WRPACProvidersList/StatusDetn/EU",
			"http://uri.etsi.org/19602/WRPACProvidersList/schemerules/EU"},
		{"G", etsi119602.LoTETypeWRPRCProviders,
			"http://uri.etsi.org/19602/WRPRCrovidersList/StatusDetn/EU",
			"http://uri.etsi.org/19602/WRPRCProvidersList/schemerules/EU"},
		{"H", etsi119602.LoTETypePubEAAProviders,
			"http://uri.etsi.org/19602/PubEAAProvidersList/StatusDetn/EU",
			"http://uri.etsi.org/19602/PubEAAProvidersList/schemerules/EU"},
		{"I", etsi119602.LoTETypeRegistrarsAndRegisters,
			"http://uri.etsi.org/19602/RegistrarsAndRegistersList/StatusDetn/EU",
			"http://uri.etsi.org/19602/RegistrarsAndRegistersList/schemerules/EU"},
	}
	for _, tt := range tests {
		t.Run("Annex"+tt.annex, func(t *testing.T) {
			_, si, xmlDoc := generateLoTEFromScheme(t, schemeInfoBaseYAML+`schemeType: "`+tt.loteType+"\"\n")

			assert.Equal(t, tt.statusDetn, si["StatusDeterminationApproach"])
			assert.Equal(t, []any{map[string]any{"lang": "en", "uriValue": tt.communityRules}},
				si["SchemeTypeCommunityRules"])

			parsed, err := etsi119602.ParseLoTEXML([]byte(xmlDoc))
			require.NoError(t, err)
			assert.Equal(t, tt.statusDetn, parsed.ListAndSchemeInformation.StatusDeterminationApproach)
			assert.Equal(t, []etsi119602.NonEmptyMultiLangURI{{Lang: "en", URIValue: tt.communityRules}},
				parsed.ListAndSchemeInformation.SchemeTypeCommunityRules)
		})
	}
}

func TestGenerateLoTE_ExplicitValuesOverrideAnnexDefaults(t *testing.T) {
	for _, loteType := range []string{etsi119602.LoTETypeWRPACProviders, etsi119602.LoTETypeWRPRCProviders} {
		t.Run(loteType, func(t *testing.T) {
			schemeYAML := schemeInfoBaseYAML + `schemeType: "` + loteType + `"
statusDeterminationApproach: "https://operator.example.com/status-determination"
schemeTypeCommunityRules:
  - language: sv
    value: "https://operator.example.com/regler"
`
			lote, _, _ := generateLoTEFromScheme(t, schemeYAML)
			si := lote.ListAndSchemeInformation
			assert.Equal(t, "https://operator.example.com/status-determination", si.StatusDeterminationApproach)
			assert.Equal(t, []etsi119602.NonEmptyMultiLangURI{{Lang: "sv", URIValue: "https://operator.example.com/regler"}},
				si.SchemeTypeCommunityRules)
		})
	}
}

func TestGenerateLoTE_NoAnnexDefaultsForOtherTypes(t *testing.T) {
	lote, si, _ := generateLoTEFromScheme(t, schemeInfoBaseYAML+`schemeType: "http://example.com/lote"`+"\n")
	assert.Empty(t, lote.ListAndSchemeInformation.StatusDeterminationApproach)
	assert.Empty(t, lote.ListAndSchemeInformation.SchemeTypeCommunityRules)
	assert.NotContains(t, si, "StatusDeterminationApproach")
	assert.NotContains(t, si, "SchemeTypeCommunityRules")
}

func TestGenerateLoTE_UnknownSchemeKeyRefused(t *testing.T) {
	dir := t.TempDir()
	schemeYAML := schemeInfoBaseYAML + `schemeType: "http://example.com/lote"
distributionPoint:
  - "https://operator.example.com/list.json"
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scheme.yaml"), []byte(schemeYAML), 0600))
	_, err := GenerateLoTE(nil, NewContext(), dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), filepath.Join(dir, "scheme.yaml"))
	assert.Contains(t, err.Error(), "distributionPoint")
}

func TestGenerateLoTE_UnknownNestedSchemeKeyRefused(t *testing.T) {
	dir := t.TempDir()
	schemeYAML := schemeInfoBaseYAML + `schemeType: "http://example.com/lote"
schemeOperatorAddress:
  postal:
    street: "Storgatan 1"
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scheme.yaml"), []byte(schemeYAML), 0600))
	_, err := GenerateLoTE(nil, NewContext(), dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "street")
}

// A scheme.yaml in the shape the sirosfoundation/trust-lists lists use, with
// none of the explicit scheme information keys, generates as before: none of
// the new elements appear in JSON or XML.
func TestGenerateLoTE_SchemeWithoutNewKeysUnchanged(t *testing.T) {
	schemeYAML := `operatorNames:
  - language: en
    value: "SIROS Foundation"

schemeName:
  - language: en
    value: "SIROS Demo Trust List"

schemeType: "http://uri.etsi.org/TrstSvc/TrustedList/TSLType/EUgeneric"

territory: "demo"

sequenceNumber: 1

validityDays: 180

distributionPoints:
  - "https://trust.siros.org/siros-demo.xml"
`
	_, si, xmlDoc := generateLoTEFromScheme(t, schemeYAML)

	keys := make([]string, 0, len(si))
	for k := range si {
		keys = append(keys, k)
	}
	assert.ElementsMatch(t, []string{
		"LoTEVersionIdentifier", "LoTESequenceNumber", "LoTEType", "SchemeOperatorName",
		"SchemeName", "SchemeTerritory", "ListIssueDateTime", "NextUpdate", "DistributionPoints",
	}, keys)
	assert.Equal(t, []any{"https://trust.siros.org/siros-demo.xml"}, si["DistributionPoints"])

	for _, elem := range []string{
		"<SchemeOperatorAddress>", "<SchemeInformationURI>", "<SchemeTypeCommunityRules>", "<PolicyOrLegalNotice>",
	} {
		assert.False(t, strings.Contains(xmlDoc, elem), "unexpected %s in XML", elem)
	}
	assert.Contains(t, xmlDoc, "<DistributionPoints>")
}

func TestGenerateLoTE_IncompleteSchemeOperatorAddressRefused(t *testing.T) {
	tests := map[string]struct{ address, missing string }{
		"no electronic": {`  postal:
    streetAddress: "Storgatan 1"
    locality: "Stockholm"
    countryName: "SE"
`, "electronic"},
		"no locality": {`  postal:
    streetAddress: "Storgatan 1"
    countryName: "SE"
  electronic:
    - "mailto:operator@example.com"
`, "postal.locality"},
		"no street or country": {`  postal:
    locality: "Stockholm"
  electronic:
    - "mailto:operator@example.com"
`, "postal.streetAddress, postal.countryName"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			schemeYAML := schemeInfoBaseYAML + `schemeType: "http://example.com/lote"
schemeOperatorAddress:
` + tt.address
			require.NoError(t, os.WriteFile(filepath.Join(dir, "scheme.yaml"), []byte(schemeYAML), 0600))
			_, err := GenerateLoTE(nil, NewContext(), dir)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "schemeOperatorAddress is missing "+tt.missing)
		})
	}
}

func TestGenerateLoTE_SecondYAMLDocumentRefused(t *testing.T) {
	dir := t.TempDir()
	schemeYAML := schemeInfoBaseYAML + `schemeType: "http://example.com/lote"
---
unknownKey: true
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scheme.yaml"), []byte(schemeYAML), 0600))
	_, err := GenerateLoTE(nil, NewContext(), dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), filepath.Join(dir, "scheme.yaml"))
	assert.Contains(t, err.Error(), "unexpected YAML document")
}

func TestGenerateLoTE_IncompleteMultiLangEntryRefused(t *testing.T) {
	tests := map[string]struct{ yaml, key string }{
		"information URI without value": {`schemeInformationURI:
  - language: en
`, "schemeInformationURI[0]"},
		"community rules without language": {`schemeTypeCommunityRules:
  - value: "https://operator.example.com/rules"
`, "schemeTypeCommunityRules[0]"},
		"policy without value": {`policyOrLegalNotice:
  policies:
    - language: en
`, "policyOrLegalNotice.policies[0]"},
		"legal notice without language": {`policyOrLegalNotice:
  legalNotices:
    - language: en
      value: "Notice"
    - value: "Notice"
`, "policyOrLegalNotice.legalNotices[1]"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			schemeYAML := schemeInfoBaseYAML + "schemeType: \"http://example.com/lote\"\n" + tt.yaml
			require.NoError(t, os.WriteFile(filepath.Join(dir, "scheme.yaml"), []byte(schemeYAML), 0600))
			_, err := GenerateLoTE(nil, NewContext(), dir)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.key+" needs both language and value")
		})
	}
}
