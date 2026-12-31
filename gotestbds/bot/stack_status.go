package bot

import "fmt"

// stackStatusNames holds the names of the protocol.ItemStackResponseStatus
// constants, which count up from zero.
var stackStatusNames = [...]string{
	"OK",
	"Error",
	"InvalidRequestActionType",
	"ActionRequestNotAllowed",
	"ScreenHandlerEndRequestFailed",
	"ItemRequestActionHandlerCommitFailed",
	"InvalidRequestCraftActionType",
	"InvalidCraftRequest",
	"InvalidCraftRequestScreen",
	"InvalidCraftResult",
	"InvalidCraftResultIndex",
	"InvalidCraftResultItem",
	"InvalidItemNetId",
	"MissingCreatedOutputContainer",
	"FailedToSetCreatedItemOutputSlot",
	"RequestAlreadyInProgress",
	"FailedToInitSparseContainer",
	"ResultTransferFailed",
	"ExpectedItemSlotNotFullyConsumed",
	"ExpectedAnywhereItemNotFullyConsumed",
	"ItemAlreadyConsumedFromSlot",
	"ConsumedTooMuchFromSlot",
	"MismatchSlotExpectedConsumedItem",
	"MismatchSlotExpectedConsumedItemNetIdVariant",
	"FailedToMatchExpectedSlotConsumedItem",
	"FailedToMatchExpectedAllowedAnywhereConsumedItem",
	"ConsumedItemOutOfAllowedSlotRange",
	"ConsumedItemNotAllowed",
	"PlayerNotInCreativeMode",
	"InvalidExperimentalRecipeRequest",
	"FailedToCraftCreative",
	"FailedToGetLevelRecipe",
	"FailedToFindRecipeByNetId",
	"MismatchedCraftingSize",
	"MissingInputSparseContainer",
	"MismatchedRecipeForInputGridItems",
	"EmptyCraftResults",
	"FailedToEnchant",
	"MissingInputItem",
	"InsufficientPlayerLevelToEnchant",
	"MissingMaterialItem",
	"MissingActor",
	"UnknownPrimaryEffect",
	"PrimaryEffectOutOfRange",
	"PrimaryEffectUnavailable",
	"SecondaryEffectOutOfRange",
	"SecondaryEffectUnavailable",
	"DstContainerEqualToCreatedOutputContainer",
	"DstContainerAndSlotEqualToSrcContainerAndSlot",
	"FailedToValidateSrcSlot",
	"FailedToValidateDstSlot",
	"InvalidAdjustedAmount",
	"InvalidItemSetType",
	"InvalidTransferAmount",
	"CannotSwapItem",
	"CannotPlaceItem",
	"UnhandledItemSetType",
	"InvalidRemovedAmount",
	"InvalidRegion",
	"CannotDropItem",
	"CannotDestroyItem",
	"InvalidSourceContainer",
	"ItemNotConsumed",
	"InvalidNumCrafts",
	"InvalidCraftResultStackSize",
	"CannotRemoveItem",
	"CannotConsumeItem",
	"ScreenStackError",
}

// stackStatusName names the reason the server gave for a stack request.
func stackStatusName(status uint8) string {
	if int(status) < len(stackStatusNames) {
		return stackStatusNames[status]
	}
	return fmt.Sprintf("unknown reason %d", status)
}
