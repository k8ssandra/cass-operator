package oplabels

import (
	"regexp"
	"strings"
	"testing"

	api "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	"github.com/stretchr/testify/require"
)

/*
*
A valid label must be an empty string or consist of alphanumeric characters,
'-', '_' or '.', and must start and end with an alphanumeric.
*/
func TestLabelValueClean(t *testing.T) {
	cleaned := api.CleanLabelValue("TestCluster")
	require.Equal(t, "TestCluster", cleaned,
		"expect label name to not be cleaned as no need")

	cleaned = api.CleanLabelValue("Test Cluster")
	require.Equal(t, "TestCluster", cleaned,
		"expect space to be cleaned")

	cleaned = api.CleanLabelValue("+!*(-_)cor @#$%^&rect_ LABEL.name-1=<>_?,.")
	require.Equal(t, "correct_LABEL.name-1", cleaned,
		"expect label name w/ outlier chars to be cleaned")

	cleaned = api.CleanLabelValue("cor!@#$%^&*()rect__ LABEL.name")
	require.Equal(t, "correct__LABEL.name", cleaned,
		"expect label name w/ inside chars to be cleaned")

	cleaned = api.CleanLabelValue("correct")
	require.Equal(t, "correct", cleaned,
		"expect label name without chars to be correct")

	cleaned = api.CleanLabelValue("")
	require.Empty(t, cleaned,
		"expect label name as empty without chars to be correct")

	cleaned = api.CleanLabelValue("-_!@#$%-^&*.()<>?._-&*.")
	require.Empty(t, cleaned,
		"expect label name as empty as contains all bad chars")

	cleaned = api.CleanLabelValue("-_!@#$%-^&*.()<>?._-&*.X")
	require.Equal(t, "X", cleaned,
		"expect label name as last char only")

	cleaned = api.CleanLabelValue("Y-_!@#$%-^&*.()<>?._-&*.")
	require.Equal(t, "Y", cleaned,
		"expect label name as first char only")
}

func TestWhitelistRegex(t *testing.T) {
	whitelistRegex := regexp.MustCompile(`(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?`)
	unclean := "+!*(-_)cor @#$%^&rect _ LABEL.name-1=<>_?,."
	regexpResult := whitelistRegex.FindAllString(strings.ReplaceAll(unclean, " ", ""), -1)
	require.Equal(t, "correct_LABEL.name-1", strings.Join(regexpResult, ""))

	unclean = "+!*(-_)cor @#$   %^&re _c-t-.LABEL.name-1=<>_?,."
	regexpResult = whitelistRegex.FindAllString(strings.ReplaceAll(unclean, " ", ""), -1)
	require.Equal(t, "corre_c-t-.LABEL.name-1", strings.Join(regexpResult, ""))
}
