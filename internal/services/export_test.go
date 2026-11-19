package services

// These aliases expose unexported identifiers to the external test package.
var (
	BuildThirdPartyAuthCreateBody = buildThirdPartyAuthCreateBody
	ComputeSecretDigest           = computeSecretDigest
	DecodeDatabaseConfig          = decodeDatabaseConfig
	IsDataApiDisabled             = isDataApiDisabled
	NullableDescription           = nullableDescription
	ParseConfig                   = parseConfig
	ReadOnlyStorageKeys           = readOnlyStorageKeys
	ReadOnlyStorageWarning        = readOnlyStorageWarning
	ResolveAPIKeyImportID         = resolveAPIKeyImportID
	RestoreReadOnlyStorageKeys    = restoreReadOnlyStorageKeys
	SetThirdPartyAuthState        = setThirdPartyAuthState
	WaitForAuthServiceActive      = waitForAuthServiceActive
	WaitForProjectActive          = waitForProjectActive
	WaitForServicesActive         = waitForServicesActive
)

// BundleMetadata is the edge function bundle metadata part.
type BundleMetadata = bundleMetadata
