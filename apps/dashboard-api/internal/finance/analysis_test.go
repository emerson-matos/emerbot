package finance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apiauth "github.com/emerson/emerbot/apps/dashboard-api/internal/auth"
	"github.com/emerson/emerbot/packages/domain"
	pkgfinance "github.com/emerson/emerbot/packages/finance"
	"github.com/emerson/emerbot/packages/finance/analytics"
)

// analysisRequest builds an authenticated GET against the analysis endpoint.
func analysisRequest(query string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/analysis/monthly"+query, nil)
	claims := apiauth.Claims{UserID: testUser}
	return req.WithContext(apiauth.WithClaims(req.Context(), claims))
}

func projectionExperimentRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/analysis/projection-experiment", nil)
	return req.WithContext(apiauth.WithClaims(req.Context(), apiauth.Claims{UserID: testUser}))
}

func seedPaidEntry(t *testing.T, store pkgfinance.Store, date string, amount domain.Money, category string, kind domain.EntryType) {
	t.Helper()
	d, err := domain.ParseCalendarDate(date)
	if err != nil {
		t.Fatalf("parse date %q: %v", date, err)
	}
	// Income seeded here is a sale, spelled out rather than left to
	// domain.IsRevenue's migration shim — an entry with no origin is legacy
	// data, and these tests are about what the app writes today.
	origin := domain.IncomeOrigin("")
	if kind == domain.EntryTypeIncome {
		origin = domain.OriginVenda
	}
	entry, err := domain.NewFinancialEntry(domain.NewFinancialEntryInput{
		UserID:          testUser,
		TransactionDate: d,
		Amount:          amount,
		Category:        category,
		Type:            kind,
		Origin:          origin,
		PaymentStatus:   domain.PaymentStatusPaid,
		PaymentDate:     &d,
		Source:          domain.SourceManual,
	})
	if err != nil {
		t.Fatalf("new entry: %v", err)
	}
	if err := store.SaveEntry(context.Background(), entry); err != nil {
		t.Fatalf("save entry: %v", err)
	}
}

func TestAnalysisMonthlyReturnsTheWholeAnalysis(t *testing.T) {
	store := pkgfinance.NewInMemoryStore()
	month := time.Now().Format("2006-01")
	seedPaidEntry(t, store, month+"-01", 250000, "venda_balcao", domain.EntryTypeIncome)
	seedPaidEntry(t, store, month+"-02", 100000, "aluguel", domain.EntryTypeExpense)

	rec := httptest.NewRecorder()
	NewAnalysisHandler(store, time.UTC).Monthly(rec, analysisRequest(""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var got analytics.Analysis
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// No month parameter means the current one.
	if got.Month != month {
		t.Errorf("Month = %q, want %q", got.Month, month)
	}
	if got.KPIs.Faturamento != 250000 || got.KPIs.Despesa != 100000 {
		t.Errorf("KPIs = %+v, want the seeded totals", got.KPIs)
	}
	if len(got.Weekdays) != 7 {
		t.Errorf("Weekdays = %d, want 7", len(got.Weekdays))
	}
	if len(got.ExpenseComposition) != 1 || got.ExpenseComposition[0].CategoryID != "aluguel" {
		t.Errorf("ExpenseComposition = %+v, want the seeded expense", got.ExpenseComposition)
	}
	if len(got.History) != analytics.HistoryMonths {
		t.Errorf("History = %d months, want %d", len(got.History), analytics.HistoryMonths)
	}
}

func TestAnalysisMonthlyRejectsAMalformedMonth(t *testing.T) {
	rec := httptest.NewRecorder()
	NewAnalysisHandler(pkgfinance.NewInMemoryStore(), time.UTC).Monthly(rec, analysisRequest("?month=julho"))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for a month the caller got wrong", rec.Code)
	}
}

func TestAnalysisMonthlyRequiresAuth(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/analysis/monthly", nil)
	NewAnalysisHandler(pkgfinance.NewInMemoryStore(), time.UTC).Monthly(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 without claims", rec.Code)
	}
}

func TestProjectionExperimentReturnsAnObservationPayload(t *testing.T) {
	rec := httptest.NewRecorder()
	NewAnalysisHandler(pkgfinance.NewInMemoryStore(), time.UTC).ProjectionExperiment(rec, projectionExperimentRequest())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got analytics.ProjectionExperiment
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode experiment: %v", err)
	}
	if got.Current.Available {
		t.Error("empty ledger returned an available experiment")
	}
}
