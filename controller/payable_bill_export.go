package controller

import (
	"net/http"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/xuri/excelize/v2"
)

// writePayableBillExport writes the header and the rows into an xlsx download. The columns listed in
// amountColumns (1-based) get the six-decimal number style on every row where the cell holds a number.
func writePayableBillExport(c *gin.Context, filename string, headerKeys []string, rows [][]any, amountColumns []int) {
	file := excelize.NewFile()
	defer func() { _ = file.Close() }()
	sheet := file.GetSheetName(0)
	amountStyle, err := file.NewStyle(&excelize.Style{CustomNumFmt: new("0.000000")})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	header := make([]any, len(headerKeys))
	for i, key := range headerKeys {
		header[i] = i18n.T(c, key)
	}
	if err := file.SetSheetRow(sheet, "A1", &header); err != nil {
		common.ApiError(c, err)
		return
	}
	for i, cells := range rows {
		start, _ := excelize.CoordinatesToCellName(1, i+2)
		if err := file.SetSheetRow(sheet, start, &cells); err != nil {
			common.ApiError(c, err)
			return
		}
		for _, column := range amountColumns {
			if _, isNumber := cells[column-1].(float64); !isNumber {
				continue
			}
			cell, _ := excelize.CoordinatesToCellName(column, i+2)
			if err := file.SetCellStyle(sheet, cell, cell, amountStyle); err != nil {
				common.ApiError(c, err)
				return
			}
		}
	}

	c.Header("Content-Type", receivableBillExportContentType)
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Status(http.StatusOK)
	if err := file.Write(c.Writer); err != nil {
		common.SysError(common.LogText("Failed to write payable bill export: %v", err))
	}
}

// payableExportColumn is one column of the channel usage export, in order, with the cells it writes.
// amount marks the money columns, which get the six-decimal number style.
type payableExportColumn struct {
	header string
	amount bool
	cell   func(usage payableUsageView) any
}

// payableUsageExportColumns returns the column set of the channel usage export for a super administrator,
// in order. The supplier export drops the site ID and site name columns.
func payableUsageExportColumns(c *gin.Context) []payableExportColumn {
	deltaKeys := map[string]string{
		model.PayableDeltaFirstSync:  i18n.MsgPayableBillDeltaFirstSync,
		model.PayableDeltaNewChannel: i18n.MsgPayableBillDeltaNewChannel,
		model.PayableDeltaRollback:   i18n.MsgPayableBillDeltaRollback,
	}
	// The sources of both site-level rules read "Rule".
	sourceKeys := map[string]string{
		model.PayableProviderManual:         i18n.MsgPayableBillSourceManual,
		model.PayableProviderParsed:         i18n.MsgPayableBillSourceParsed,
		model.PayableProviderInherited:      i18n.MsgPayableBillSourceInherited,
		model.PayableProviderUnknown:        i18n.MsgPayableBillSourceUnknown,
		model.PayableProviderRuleAll:        i18n.MsgPayableBillSourceRule,
		model.PayableProviderRuleUnresolved: i18n.MsgPayableBillSourceRule,
	}
	return []payableExportColumn{
		{header: i18n.MsgPayableBillExportTaskID, cell: func(usage payableUsageView) any { return usage.TaskId }},
		{header: i18n.MsgPayableBillExportBillDate, cell: func(usage payableUsageView) any {
			date, _ := model.ReceivableBillDayStart(usage.BillDate)
			return date.Format("2006-01-02")
		}},
		{header: i18n.MsgPayableBillExportSiteID, cell: func(usage payableUsageView) any { return usage.SiteId }},
		{header: i18n.MsgPayableBillExportSiteName, cell: func(usage payableUsageView) any { return usage.SiteName }},
		// Cells the page shows as a dash stay empty.
		{header: i18n.MsgPayableBillExportLocalChannelID, cell: func(usage payableUsageView) any {
			if usage.LocalChannelId <= 0 {
				return nil
			}
			return usage.LocalChannelId
		}},
		{header: i18n.MsgPayableBillExportLocalChannelName, cell: func(usage payableUsageView) any {
			if usage.LocalChannelId <= 0 {
				return nil
			}
			if usage.LocalChannelName == nil {
				return i18n.T(c, i18n.MsgPayableBillLocalChannelMissing)
			}
			return *usage.LocalChannelName
		}},
		{header: i18n.MsgPayableBillExportRemoteChannelID, cell: func(usage payableUsageView) any { return usage.RemoteChannelId }},
		{header: i18n.MsgPayableBillExportRemoteChannelName, cell: func(usage payableUsageView) any { return usage.RemoteChannelName }},
		{header: i18n.MsgPayableBillExportRemoteChannelStatus, cell: func(usage payableUsageView) any {
			if usage.RemoteChannelStatus == nil {
				return nil
			}
			switch *usage.RemoteChannelStatus {
			case common.ChannelStatusEnabled:
				return i18n.T(c, i18n.MsgPayableBillChannelEnabled)
			case common.ChannelStatusManuallyDisabled, common.ChannelStatusAutoDisabled:
				return i18n.T(c, i18n.MsgPayableBillChannelDisabled)
			default:
				return i18n.T(c, i18n.MsgPayableBillChannelStatusUnknown)
			}
		}},
		{header: i18n.MsgPayableBillExportRemoteChannelStatusType, cell: func(usage payableUsageView) any {
			if usage.RemoteChannelStatus == nil {
				return nil
			}
			switch *usage.RemoteChannelStatus {
			case common.ChannelStatusManuallyDisabled:
				return i18n.T(c, i18n.MsgPayableBillChannelManuallyDisabled)
			case common.ChannelStatusAutoDisabled:
				return i18n.T(c, i18n.MsgPayableBillChannelAutoDisabled)
			default:
				return nil
			}
		}},
		{header: i18n.MsgPayableBillExportRemoteChannelGroup, cell: func(usage payableUsageView) any { return usage.RemoteChannelGroup }},
		{header: i18n.MsgPayableBillExportDeltaAmount, amount: true, cell: func(usage payableUsageView) any {
			if usage.DeltaQuota == nil {
				return nil
			}
			return model.ReceivableAmount(*usage.DeltaQuota, usage.QuotaPerUnit).Round(6).InexactFloat64()
		}},
		{header: i18n.MsgPayableBillExportUsedAmount, amount: true, cell: func(usage payableUsageView) any {
			return model.ReceivableAmount(usage.UsedQuota, usage.QuotaPerUnit).Round(6).InexactFloat64()
		}},
		{header: i18n.MsgPayableBillExportDeltaNote, cell: func(usage payableUsageView) any {
			key, ok := deltaKeys[usage.DeltaFlag]
			if !ok {
				return nil
			}
			return i18n.T(c, key)
		}},
		{header: i18n.MsgPayableBillExportProvider, cell: func(usage payableUsageView) any {
			if usage.ProviderId == 0 {
				return i18n.T(c, i18n.MsgPayableBillProviderUnknown)
			}
			return usage.ProviderName
		}},
		// Only an effective sub-account is named; rows attributed to none stay empty.
		{header: i18n.MsgPayableBillExportSubAccount, cell: func(usage payableUsageView) any {
			if usage.SubAccountUserId == 0 {
				return nil
			}
			return usage.SubAccountUsername
		}},
		{header: i18n.MsgPayableBillExportProviderSource, cell: func(usage payableUsageView) any {
			sourceKey, ok := sourceKeys[usage.ProviderSource]
			if !ok {
				sourceKey = i18n.MsgPayableBillSourceUnknown
			}
			return i18n.T(c, sourceKey)
		}},
		{header: i18n.MsgPayableBillExportSyncedAt, cell: func(usage payableUsageView) any {
			if usage.SyncedAt == 0 {
				return nil
			}
			return time.Unix(usage.SyncedAt, 0).In(model.ReceivableBillLocation).Format("2006-01-02 15:04:05")
		}},
		// Counted only when the pull is complete and the site-day is not settled by usage details, as in the provider bills.
		{header: i18n.MsgPayableBillExportCounted, cell: func(usage payableUsageView) any {
			if usage.Counted && !usage.UsageSettled {
				return i18n.T(c, i18n.MsgPayableBillCountedYes)
			}
			return i18n.T(c, i18n.MsgPayableBillCountedNo)
		}},
	}
}

// writePayableUsageExport 把明细视图按列描述写成 xlsx，金额列下标由列描述的 amount 算出。
func writePayableUsageExport(c *gin.Context, filename string, columns []payableExportColumn, views []payableUsageView) {
	headerKeys := make([]string, len(columns))
	amountColumns := make([]int, 0, 2)
	for i, column := range columns {
		headerKeys[i] = column.header
		if column.amount {
			amountColumns = append(amountColumns, i+1)
		}
	}
	rows := make([][]any, len(views))
	for i, usage := range views {
		cells := make([]any, len(columns))
		for j, column := range columns {
			cells[j] = column.cell(usage)
		}
		rows[i] = cells
	}
	writePayableBillExport(c, filename, headerKeys, rows, amountColumns)
}

// ExportPayableUsages writes the channel usage details that match the list filter into an xlsx file.
func ExportPayableUsages(c *gin.Context) {
	filter, ok := parsePayableUsageFilter(c)
	if !ok {
		return
	}
	usages, _, err := model.ListPayableUsages(filter, 0, 0)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// The platform channel comes from the same views as the list, so the page and the file agree.
	views, err := newPayableUsageViews(usages)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	columns := payableUsageExportColumns(c)
	switch c.GetInt("role") {
	case common.RoleChannelSupplierUser:
		// Channel suppliers get no site ID and site name columns (the 3rd and 4th).
		columns = slices.Delete(columns, 2, 4)
	case common.RoleSupplierSubAccountUser:
		// A provider sub-account sees only its own rows: no site columns, and the provider,
		// sub-account and provider source columns say nothing about its rows.
		columns = slices.Delete(columns, 2, 4)
		columns = slices.DeleteFunc(columns, func(column payableExportColumn) bool {
			switch column.header {
			case i18n.MsgPayableBillExportProvider, i18n.MsgPayableBillExportSubAccount, i18n.MsgPayableBillExportProviderSource:
				return true
			}
			return false
		})
	}
	writePayableUsageExport(c, "payable-channel-usages.xlsx", columns, views)
}

// ExportPayableSubAccountUsages writes the provider's sub-account channel usages that match the list filter
// into an xlsx file, with the same columns as the provider's own usage export.
func ExportPayableSubAccountUsages(c *gin.Context) {
	filter, ok := parsePayableSubAccountFilter(c)
	if !ok {
		return
	}
	usages, _, err := model.ListPayableUsages(filter, 0, 0)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views, err := newPayableUsageViews(usages)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// Like the provider's own export: no site ID and site name columns.
	columns := slices.Delete(payableUsageExportColumns(c), 2, 4)
	writePayableUsageExport(c, "payable-sub-account-usages.xlsx", columns, views)
}

// payableBillExportCells returns the six cells of a bill export row, shared by the provider bills and the
// sub-account bills: bill date, name, amount before discount, discount (payable), payable amount and note.
// The caller passes the name: the provider bills name the provider, the sub-account bills the sub-account,
// whose bills carry no provider.
func payableBillExportCells(c *gin.Context, bill model.PayableProviderBill, name string) []any {
	cells := make([]any, 6)
	date, _ := model.ReceivableBillDayStart(bill.BillDate)
	cells[0], cells[1] = date.Format("2006-01-02"), name
	cells[2] = model.ReceivableAmount(bill.DeltaQuota, bill.QuotaPerUnit).Round(6).InexactFloat64()
	// The page checks "mixed" before "missing", and so does the export.
	switch {
	case bill.DiscountMixed:
		cells[3] = i18n.T(c, i18n.MsgPayableBillDiscountMixed)
	case bill.DiscountMissing:
		cells[3] = i18n.T(c, i18n.MsgPayableBillDiscountMissing)
	case bill.Discount != nil:
		cells[3] = *bill.Discount
	}
	if bill.PayableAmount != nil {
		cells[4] = bill.PayableAmount.Round(6).InexactFloat64()
	}
	// Like the "incomplete" mark on the page: rows without a discount add nothing to the payable amount.
	if bill.DiscountMissing {
		cells[5] = i18n.T(c, i18n.MsgPayableBillPayableIncomplete)
	}
	return cells
}

// ExportPayableSubAccountBills writes the provider's sub-account bills that match the list filter into an
// xlsx file: one row per bill date and sub-account, with the same amounts and note as the provider bills.
func ExportPayableSubAccountBills(c *gin.Context) {
	filter, ok := parsePayableSubAccountFilter(c)
	if !ok {
		return
	}
	bills, _, err := model.ListPayableSubAccountBills(filter, 0, 0)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	headerKeys := []string{
		i18n.MsgPayableBillExportBillDate, i18n.MsgPayableBillExportSubAccount, i18n.MsgPayableBillExportAmount,
		i18n.MsgPayableBillExportDiscount, i18n.MsgPayableBillExportPayableAmount, i18n.MsgPayableBillExportNote,
	}
	rows := make([][]any, len(bills))
	for i, bill := range bills {
		rows[i] = payableBillExportCells(c, bill.PayableProviderBill, bill.SubAccountUsername)
	}
	writePayableBillExport(c, "payable-sub-account-bills.xlsx", headerKeys, rows, []int{3, 5})
}

// ExportPayableProviderBills writes the provider bills that match the list filter into an xlsx file.
func ExportPayableProviderBills(c *gin.Context) {
	// The sub-account filter belongs to the channel usage details only; the bills do not take it.
	if c.Query("sub_account_ids") != "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	filter, ok := parsePayableUsageFilter(c)
	if !ok {
		return
	}
	// A provider sub-account's bills have only the bill date and the amount before discount.
	if c.GetInt("role") == common.RoleSupplierSubAccountUser {
		bills, _, err := model.ListPayableSubAccountBills(filter, 0, 0)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		rows := make([][]any, len(bills))
		for i, bill := range bills {
			date, _ := model.ReceivableBillDayStart(bill.BillDate)
			rows[i] = []any{date.Format("2006-01-02"), model.ReceivableAmount(bill.DeltaQuota, bill.QuotaPerUnit).Round(6).InexactFloat64()}
		}
		writePayableBillExport(c, "payable-bills.xlsx",
			[]string{i18n.MsgPayableBillExportBillDate, i18n.MsgPayableBillExportAmount}, rows, []int{2})
		return
	}
	// As on the page, a channel supplier's bills are not split by settlement method.
	filter.MergeMethods = c.GetInt("role") == common.RoleChannelSupplierUser
	bills, _, err := model.ListPayableProviderBills(filter, 0, 0)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	headerKeys := []string{
		i18n.MsgPayableBillExportBillDate, i18n.MsgPayableBillExportProvider, i18n.MsgPayableBillExportAmount,
		i18n.MsgPayableBillExportDiscount, i18n.MsgPayableBillExportPayableAmount, i18n.MsgPayableBillExportNote,
	}
	rows := make([][]any, len(bills))
	for i, bill := range bills {
		name := bill.ProviderName
		if bill.ProviderId == 0 {
			name = i18n.T(c, i18n.MsgPayableBillProviderUnknown)
		}
		rows[i] = payableBillExportCells(c, bill, name)
	}
	writePayableBillExport(c, "payable-bills.xlsx", headerKeys, rows, []int{3, 5})
}
