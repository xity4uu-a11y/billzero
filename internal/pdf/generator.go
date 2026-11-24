package pdf

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/xity4uu-a11y/billzero/internal/money"
)

const (
	pageWidth  = 612.0
	pageHeight = 792.0
	marginL    = 48.0
	marginR    = 564.0
	contentW   = marginR - marginL
	marginTop  = 748.0
	footerY    = 44.0
	minBodyY   = 74.0
)

// Party describes either the invoice sender or the billed client.
type Party struct {
	Name    string
	Company string
	Email   string
	Address string
	TaxID   string
}

// LineItem represents a single itemized row on the invoice.
type LineItem struct {
	Description    string
	QuantityMilli  int64
	UnitPriceCents int64
	LineTotalCents int64
}

// InvoiceDocument contains all data required to render a printable PDF 1.4 invoice.
type InvoiceDocument struct {
	InvoiceNumber       string
	Status              string
	IssueDate           string
	DueDate             string
	Currency            string
	Sender              Party
	Client              Party
	Items               []LineItem
	SubtotalCents       int64
	TaxBps              int64
	TaxCents            int64
	DiscountCents       int64
	TotalCents          int64
	PaymentLinkURL      string
	PaymentLinkMode     string
	Notes               string
	PaymentInstructions string
}

type rgb struct {
	r, g, b float64
}

var (
	colInk        = rgb{0.067, 0.067, 0.075} // #111113
	colText       = rgb{0.153, 0.153, 0.165} // #27272A
	colMuted      = rgb{0.443, 0.443, 0.478} // #71717A
	colBorder     = rgb{0.894, 0.894, 0.906} // #E4E4E7
	colBorderDark = rgb{0.831, 0.831, 0.847} // #D4D4D8
	colSurface    = rgb{0.976, 0.976, 0.984} // #F9F9FB
	colHeaderBg   = rgb{0.957, 0.957, 0.961} // #F4F4F5

	colPaidBg     = rgb{0.941, 0.992, 0.957}
	colPaidText   = rgb{0.082, 0.502, 0.239}
	colPaidBorder = rgb{0.733, 0.969, 0.816}

	colWarnBg     = rgb{1.000, 0.984, 0.922}
	colWarnText   = rgb{0.706, 0.325, 0.035}
	colWarnBorder = rgb{0.992, 0.902, 0.541}

	colFailBg     = rgb{0.996, 0.949, 0.949}
	colFailText   = rgb{0.725, 0.110, 0.110}
	colFailBorder = rgb{0.996, 0.792, 0.792}
)

type linkAnnot struct {
	x1, y1, x2, y2 float64
	uri            string
}

type pageBuilder struct {
	stream bytes.Buffer
	annots []linkAnnot
}

func (p *pageBuilder) setFill(c rgb) {
	fmt.Fprintf(&p.stream, "%.3f %.3f %.3f rg\n", c.r, c.g, c.b)
}

func (p *pageBuilder) setStroke(c rgb) {
	fmt.Fprintf(&p.stream, "%.3f %.3f %.3f RG\n", c.r, c.g, c.b)
}

func (p *pageBuilder) line(x1, y1, x2, y2, width float64, c rgb) {
	fmt.Fprintf(&p.stream, "q %.2f w %.3f %.3f %.3f RG %.2f %.2f m %.2f %.2f l S Q\n",
		width, c.r, c.g, c.b, x1, y1, x2, y2)
}

func (p *pageBuilder) fillRect(x, y, w, h float64, c rgb) {
	fmt.Fprintf(&p.stream, "q %.3f %.3f %.3f rg %.2f %.2f %.2f %.2f re f Q\n",
		c.r, c.g, c.b, x, y, w, h)
}

func (p *pageBuilder) fillStrokeRect(x, y, w, h float64, fill, stroke rgb, lineWidth float64) {
	fmt.Fprintf(&p.stream, "q %.2f w %.3f %.3f %.3f rg %.3f %.3f %.3f RG %.2f %.2f %.2f %.2f re B Q\n",
		lineWidth, fill.r, fill.g, fill.b, stroke.r, stroke.g, stroke.b, x, y, w, h)
}

func (p *pageBuilder) textLeft(font string, size, x, y float64, c rgb, text string) {
	clean := sanitizeWinAnsi(text)
	fmt.Fprintf(&p.stream, "BT /%s %.2f Tf %.3f %.3f %.3f rg 1 0 0 1 %.2f %.2f Tm (%s) Tj ET\n",
		font, size, c.r, c.g, c.b, x, y, escapePDFString(clean))
}

func (p *pageBuilder) textRight(font string, size, rightX, y float64, c rgb, text string) {
	clean := sanitizeWinAnsi(text)
	w := estimateTextWidth(font, size, clean)
	p.textLeft(font, size, rightX-w, y, c, clean)
}

func (p *pageBuilder) textCenter(font string, size, centerX, y float64, c rgb, text string) {
	clean := sanitizeWinAnsi(text)
	w := estimateTextWidth(font, size, clean)
	p.textLeft(font, size, centerX-w/2.0, y, c, clean)
}

// Generate renders an InvoiceDocument into a spec-compliant PDF 1.4 byte slice.
func Generate(doc InvoiceDocument) ([]byte, error) {
	if strings.TrimSpace(doc.InvoiceNumber) == "" {
		return nil, fmt.Errorf("invoice number is required for PDF generation")
	}
	cur := money.NormalizeCurrency(doc.Currency)
	status := strings.ToUpper(strings.TrimSpace(doc.Status))
	if status == "" {
		status = "DRAFT"
	}

	var pages []*pageBuilder
	newPage := func() *pageBuilder {
		pb := &pageBuilder{}
		pages = append(pages, pb)
		return pb
	}

	pb := newPage()

	// Top hairline accent
	pb.fillRect(marginL, marginTop+8, contentW, 2.0, colInk)

	// Left Header: Sender
	yLeft := marginTop - 16
	senderTitle := strings.TrimSpace(doc.Sender.Name)
	if senderTitle == "" {
		senderTitle = strings.TrimSpace(doc.Sender.Company)
	}
	if senderTitle == "" {
		senderTitle = "BillZero Studio"
	}
	pb.textLeft("F2", 16, marginL, yLeft, colInk, senderTitle)
	yLeft -= 16

	for _, addrLine := range splitAddressLines(doc.Sender.Address, 240, "F1", 9) {
		pb.textLeft("F1", 9, marginL, yLeft, colMuted, addrLine)
		yLeft -= 12.5
	}
	if strings.TrimSpace(doc.Sender.Email) != "" {
		pb.textLeft("F1", 9, marginL, yLeft, colMuted, doc.Sender.Email)
		yLeft -= 12.5
	}
	if strings.TrimSpace(doc.Sender.TaxID) != "" {
		pb.textLeft("F1", 8.5, marginL, yLeft, colMuted, "Tax ID: "+doc.Sender.TaxID)
		yLeft -= 12.5
	}

	// Right Header: INVOICE + Metadata + Status pill
	yRight := marginTop - 16
	pb.textRight("F2", 20, marginR, yRight, colInk, "INVOICE")
	yRight -= 17
	pb.textRight("F4", 10.5, marginR, yRight, colText, "#"+doc.InvoiceNumber)
	yRight -= 20

	// Status badge
	badgeBg, badgeTxt, badgeBorder := statusColors(status)
	badgeW := estimateTextWidth("F2", 7.5, status) + 18
	if badgeW < 54 {
		badgeW = 54
	}
	badgeH := 16.0
	badgeX := marginR - badgeW
	pb.fillStrokeRect(badgeX, yRight-3, badgeW, badgeH, badgeBg, badgeBorder, 0.7)
	pb.textCenter("F2", 7.5, badgeX+badgeW/2, yRight+2.2, badgeTxt, status)
	yRight -= 18

	pb.textRight("F1", 8.5, marginR-86, yRight, colMuted, "Issued")
	pb.textRight("F3", 8.5, marginR, yRight, colText, doc.IssueDate)
	yRight -= 13
	pb.textRight("F1", 8.5, marginR-86, yRight, colMuted, "Due Date")
	pb.textRight("F3", 8.5, marginR, yRight, colText, doc.DueDate)
	yRight -= 10

	y := yLeft
	if yRight < y {
		y = yRight
	}
	y -= 10
	pb.line(marginL, y, marginR, y, 0.6, colBorder)
	y -= 20

	// Bill To (Left) & Summary Box (Right)
	blockTop := y
	pb.textLeft("F2", 7.5, marginL, y, colMuted, "BILL TO")
	y -= 14

	clientPrimary := strings.TrimSpace(doc.Client.Name)
	if clientPrimary == "" {
		clientPrimary = "Client"
	}
	pb.textLeft("F2", 11, marginL, y, colInk, clientPrimary)
	y -= 14
	if strings.TrimSpace(doc.Client.Company) != "" && !strings.EqualFold(doc.Client.Company, doc.Client.Name) {
		pb.textLeft("F1", 9.5, marginL, y, colText, doc.Client.Company)
		y -= 13
	}
	for _, addrLine := range splitAddressLines(doc.Client.Address, 260, "F1", 9) {
		pb.textLeft("F1", 9, marginL, y, colMuted, addrLine)
		y -= 12.5
	}
	if strings.TrimSpace(doc.Client.Email) != "" {
		pb.textLeft("F1", 9, marginL, y, colMuted, doc.Client.Email)
		y -= 12.5
	}
	if strings.TrimSpace(doc.Client.TaxID) != "" {
		pb.textLeft("F1", 8.5, marginL, y, colMuted, "Tax ID: "+doc.Client.TaxID)
		y -= 12.5
	}

	// Summary Box on right
	boxW := 206.0
	boxH := 64.0
	boxX := marginR - boxW
	boxY := blockTop - boxH + 8
	pb.fillStrokeRect(boxX, boxY, boxW, boxH, colSurface, colBorder, 0.6)
	amtLabel := "AMOUNT DUE"
	if status == "PAID" {
		amtLabel = "AMOUNT PAID"
	}
	pb.textLeft("F2", 7.5, boxX+14, boxY+boxH-17, colMuted, amtLabel)
	pb.textLeft("F4", 15.5, boxX+14, boxY+boxH-38, colInk, money.FormatCents(doc.TotalCents, cur))
	pb.textLeft("F1", 8, boxX+14, boxY+11, colMuted, fmt.Sprintf("Currency: %s   |   Items: %d", cur, len(doc.Items)))

	if boxY-10 < y {
		y = boxY - 10
	}
	y -= 16

	// Table helper
	drawTableHeader := func(p *pageBuilder, startY float64) float64 {
		hdrH := 22.0
		p.fillRect(marginL, startY-hdrH, contentW, hdrH, colHeaderBg)
		p.line(marginL, startY, marginR, startY, 0.6, colBorderDark)
		p.line(marginL, startY-hdrH, marginR, startY-hdrH, 0.6, colBorderDark)

		labelY := startY - 14.2
		p.textLeft("F2", 7.5, marginL+8, labelY, colMuted, "DESCRIPTION")
		p.textRight("F2", 7.5, 388, labelY, colMuted, "QTY")
		p.textRight("F2", 7.5, 474, labelY, colMuted, "UNIT RATE")
		p.textRight("F2", 7.5, marginR-8, labelY, colMuted, "AMOUNT")
		return startY - hdrH
	}

	startContinuationPage := func(withTableHeader bool) {
		pb = newPage()
		pb.fillRect(marginL, marginTop+8, contentW, 1.2, colInk)
		pb.textLeft("F2", 10, marginL, marginTop-12, colInk, senderTitle)
		pb.textRight("F3", 9, marginR, marginTop-12, colMuted, fmt.Sprintf("INVOICE #%s (Continued)", doc.InvoiceNumber))
		pb.line(marginL, marginTop-22, marginR, marginTop-22, 0.5, colBorder)
		y = marginTop - 36
		if withTableHeader {
			y = drawTableHeader(pb, y)
		}
	}

	y = drawTableHeader(pb, y)

	descColW := 268.0
	for idx, item := range doc.Items {
		descLines := wrapText(item.Description, descColW, "F1", 9.5)
		if len(descLines) == 0 {
			descLines = []string{"Service"}
		}
		rowH := float64(len(descLines))*13.0 + 12.0
		if rowH < 26 {
			rowH = 26
		}
		if y-rowH < minBodyY {
			startContinuationPage(true)
		}

		// Subtle alternating stripe on even rows (>0)
		if idx%2 == 1 {
			pb.fillRect(marginL, y-rowH, contentW, rowH, colSurface)
		}

		textY := y - 15.5
		for _, dl := range descLines {
			pb.textLeft("F1", 9.5, marginL+8, textY, colText, dl)
			textY -= 13.0
		}

		firstLineY := y - 15.5
		pb.textRight("F3", 9, 388, firstLineY, colText, money.FormatQuantityMilli(item.QuantityMilli))
		pb.textRight("F3", 9, 474, firstLineY, colText, money.FormatCents(item.UnitPriceCents, cur))
		pb.textRight("F4", 9, marginR-8, firstLineY, colInk, money.FormatCents(item.LineTotalCents, cur))

		y -= rowH
		pb.line(marginL, y, marginR, y, 0.5, colBorder)
	}

	// Totals section
	totalsHeight := 78.0
	if doc.DiscountCents > 0 {
		totalsHeight += 16
	}
	if doc.TaxBps > 0 || doc.TaxCents > 0 {
		totalsHeight += 16
	}
	if y-totalsHeight < minBodyY {
		startContinuationPage(false)
	}

	y -= 18
	labelX := 356.0
	pb.textLeft("F1", 9.5, labelX, y, colMuted, "Subtotal")
	pb.textRight("F3", 9.5, marginR-8, y, colText, money.FormatCents(doc.SubtotalCents, cur))
	y -= 16

	if doc.DiscountCents > 0 {
		pb.textLeft("F1", 9.5, labelX, y, colMuted, "Discount")
		pb.textRight("F3", 9.5, marginR-8, y, colText, "-"+money.FormatCents(doc.DiscountCents, cur))
		y -= 16
	}

	if doc.TaxBps > 0 || doc.TaxCents > 0 {
		pb.textLeft("F1", 9.5, labelX, y, colMuted, fmt.Sprintf("Tax (%s)", money.FormatBps(doc.TaxBps)))
		pb.textRight("F3", 9.5, marginR-8, y, colText, money.FormatCents(doc.TaxCents, cur))
		y -= 16
	}

	pb.line(labelX, y+5, marginR, y+5, 0.9, colInk)
	y -= 12
	pb.textLeft("F2", 11, labelX, y, colInk, "TOTAL")
	pb.textRight("F4", 12, marginR-8, y, colInk, money.FormatCents(doc.TotalCents, cur))
	y -= 26

	// Online Payment Link Box with clickable URI annotation
	if strings.TrimSpace(doc.PaymentLinkURL) != "" {
		urlLines := wrapText(doc.PaymentLinkURL, contentW-28, "F3", 8.5)
		payBoxH := 42.0 + float64(len(urlLines))*11.5
		if y-payBoxH < minBodyY {
			startContinuationPage(false)
		}
		payBoxY := y - payBoxH
		pb.fillStrokeRect(marginL, payBoxY, contentW, payBoxH, colSurface, colBorderDark, 0.7)

		modeDesc := "Online Checkout (0% BillZero platform fee)"
		if doc.PaymentLinkMode == "stripe" {
			modeDesc = "Stripe Payment Link (0% BillZero platform fee)"
		} else if doc.PaymentLinkMode == "offline_sim" {
			modeDesc = "Local Checkout Preview Link (Offline Mode)"
		}
		pb.textLeft("F2", 8, marginL+14, y-16, colInk, "ONLINE PAYMENT")
		pb.textRight("F1", 8, marginR-14, y-16, colMuted, modeDesc)

		uy := y - 32
		for _, ul := range urlLines {
			pb.textLeft("F3", 8.5, marginL+14, uy, colInk, ul)
			uy -= 11.5
		}
		pb.annots = append(pb.annots, linkAnnot{
			x1:  marginL,
			y1:  payBoxY,
			x2:  marginR,
			y2:  y,
			uri: doc.PaymentLinkURL,
		})
		y = payBoxY - 18
	}

	// Notes & Payment Instructions
	renderNoteBlock := func(title, body string) {
		body = strings.TrimSpace(body)
		if body == "" {
			return
		}
		var lines []string
		for _, para := range strings.Split(body, "\n") {
			wrapped := wrapText(para, contentW, "F1", 8.8)
			if len(wrapped) == 0 {
				lines = append(lines, "")
			} else {
				lines = append(lines, wrapped...)
			}
		}
		needed := 20.0 + float64(len(lines))*12.0
		if y-needed < minBodyY {
			startContinuationPage(false)
		}
		pb.textLeft("F2", 7.5, marginL, y, colMuted, title)
		y -= 13
		for _, ln := range lines {
			if y < minBodyY {
				startContinuationPage(false)
			}
			if ln != "" {
				pb.textLeft("F1", 8.8, marginL, y, colText, ln)
			}
			y -= 12
		}
		y -= 10
	}

	renderNoteBlock("NOTES", doc.Notes)
	renderNoteBlock("PAYMENT INSTRUCTIONS", doc.PaymentInstructions)

	// Footers across all pages
	totalPages := len(pages)
	for i, p := range pages {
		p.line(marginL, footerY+14, marginR, footerY+14, 0.5, colBorder)
		p.textLeft("F1", 8, marginL, footerY, colMuted, "Generated offline with BillZero  |  Zero SaaS Fees")
		p.textRight("F3", 8, marginR, footerY, colMuted, fmt.Sprintf("Page %d of %d", i+1, totalPages))
	}

	return assemblePDF(doc, pages), nil
}

func assemblePDF(doc InvoiceDocument, pages []*pageBuilder) []byte {
	type pdfObject struct {
		id   int
		body string
	}

	// Fixed object IDs:
	// 1: Catalog
	// 2: Info
	// 3: Pages
	// 4: Font F1 (Helvetica)
	// 5: Font F2 (Helvetica-Bold)
	// 6: Font F3 (Courier)
	// 7: Font F4 (Courier-Bold)
	objects := make([]pdfObject, 0, 7+len(pages)*3)

	nextID := 8
	pageObjIDs := make([]int, 0, len(pages))
	pageExtraObjs := make([]pdfObject, 0, len(pages)*3)

	for _, p := range pages {
		contentID := nextID
		nextID++
		streamBytes := p.stream.Bytes()
		pageExtraObjs = append(pageExtraObjs, pdfObject{
			id:   contentID,
			body: fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(streamBytes), string(streamBytes)),
		})

		annotIDs := make([]int, 0, len(p.annots))
		for _, a := range p.annots {
			aid := nextID
			nextID++
			annotIDs = append(annotIDs, aid)
			pageExtraObjs = append(pageExtraObjs, pdfObject{
				id: aid,
				body: fmt.Sprintf(
					"<< /Type /Annot /Subtype /Link /Rect [%.2f %.2f %.2f %.2f] /Border [0 0 0] /A << /S /URI /URI (%s) >> >>",
					a.x1, a.y1, a.x2, a.y2, escapePDFString(sanitizeWinAnsi(a.uri)),
				),
			})
		}

		pageID := nextID
		nextID++
		pageObjIDs = append(pageObjIDs, pageID)

		annotClause := ""
		if len(annotIDs) > 0 {
			refs := make([]string, len(annotIDs))
			for i, id := range annotIDs {
				refs[i] = fmt.Sprintf("%d 0 R", id)
			}
			annotClause = fmt.Sprintf(" /Annots [%s]", strings.Join(refs, " "))
		}

		pageExtraObjs = append(pageExtraObjs, pdfObject{
			id: pageID,
			body: fmt.Sprintf(
				"<< /Type /Page /Parent 3 0 R /MediaBox [0 0 %.0f %.0f] /Resources << /Font << /F1 4 0 R /F2 5 0 R /F3 6 0 R /F4 7 0 R >> >> /Contents %d 0 R%s >>",
				pageWidth, pageHeight, contentID, annotClause,
			),
		})
	}

	kids := make([]string, len(pageObjIDs))
	for i, id := range pageObjIDs {
		kids[i] = fmt.Sprintf("%d 0 R", id)
	}

	title := fmt.Sprintf("Invoice %s", sanitizeWinAnsi(doc.InvoiceNumber))
	author := sanitizeWinAnsi(doc.Sender.Name)
	if author == "" {
		author = "BillZero"
	}

	objects = append(objects,
		pdfObject{id: 1, body: "<< /Type /Catalog /Pages 3 0 R >>"},
		pdfObject{id: 2, body: fmt.Sprintf("<< /Title (%s) /Author (%s) /Creator (BillZero Native PDF 1.4 Engine) /Producer (BillZero) >>", escapePDFString(title), escapePDFString(author))},
		pdfObject{id: 3, body: fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(pageObjIDs), strings.Join(kids, " "))},
		pdfObject{id: 4, body: "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"},
		pdfObject{id: 5, body: "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>"},
		pdfObject{id: 6, body: "<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>"},
		pdfObject{id: 7, body: "<< /Type /Font /Subtype /Type1 /BaseFont /Courier-Bold /Encoding /WinAnsiEncoding >>"},
	)
	objects = append(objects, pageExtraObjs...)

	var buf bytes.Buffer
	// Binary comment line marks binary-safe PDF 1.4 per specification
	buf.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")

	offsets := make([]int, nextID)
	for _, obj := range objects {
		offsets[obj.id] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", obj.id, obj.body)
	}

	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", nextID)
	buf.WriteString("0000000000 65535 f \n")
	for id := 1; id < nextID; id++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[id])
	}

	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R /Info 2 0 R >>\nstartxref\n%d\n%%%%EOF\n", nextID, xrefOffset)
	return buf.Bytes()
}

func statusColors(status string) (bg, txt, border rgb) {
	switch status {
	case "PAID":
		return colPaidBg, colPaidText, colPaidBorder
	case "OVERDUE":
		return colFailBg, colFailText, colFailBorder
	case "SENT":
		return colWarnBg, colWarnText, colWarnBorder
	default:
		return colSurface, colMuted, colBorderDark
	}
}

func sanitizeWinAnsi(s string) string {
	replacer := strings.NewReplacer(
		"\u2014", "-",
		"\u2013", "-",
		"\u2018", "'",
		"\u2019", "'",
		"\u201C", "\"",
		"\u201D", "\"",
		"\u2026", "...",
		"\u00A0", " ",
		"\r", "",
		"\t", "  ",
	)
	s = replacer.Replace(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 0x20 && r <= 0x7E {
			b.WriteRune(r)
		} else if r == '\n' {
			b.WriteByte(' ')
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

func escapePDFString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\', '(', ')':
			b.WriteByte('\\')
			b.WriteByte(s[i])
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func estimateTextWidth(font string, size float64, text string) float64 {
	if font == "F3" || font == "F4" {
		return float64(len(text)) * size * 0.60
	}
	boldScale := 1.0
	if font == "F2" {
		boldScale = 1.06
	}
	var units float64
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == 'i' || c == 'l' || c == '!' || c == '.' || c == ',' || c == ':' || c == ';' || c == '|' || c == '\'':
			units += 0.28
		case c == ' ' || c == 't' || c == 'f' || c == 'r' || c == 'j' || c == 'I' || c == '(' || c == ')' || c == '-':
			units += 0.34
		case c == 'm' || c == 'w' || c == 'M' || c == 'W' || c == '@' || c == '%':
			units += 0.82
		case c >= 'A' && c <= 'Z':
			units += 0.67
		case c >= '0' && c <= '9':
			units += 0.56
		default:
			units += 0.53
		}
	}
	return units * size * boldScale
}

func wrapText(text string, maxW float64, font string, size float64) []string {
	text = strings.TrimSpace(sanitizeWinAnsi(text))
	if text == "" {
		return nil
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	current := ""
	for _, word := range words {
		if current == "" {
			if estimateTextWidth(font, size, word) <= maxW {
				current = word
			} else {
				// Hard-break long unspaced tokens (e.g. URLs)
				chunks := breakLongWord(word, maxW, font, size)
				lines = append(lines, chunks[:len(chunks)-1]...)
				current = chunks[len(chunks)-1]
			}
			continue
		}
		candidate := current + " " + word
		if estimateTextWidth(font, size, candidate) <= maxW {
			current = candidate
		} else {
			lines = append(lines, current)
			if estimateTextWidth(font, size, word) <= maxW {
				current = word
			} else {
				chunks := breakLongWord(word, maxW, font, size)
				lines = append(lines, chunks[:len(chunks)-1]...)
				current = chunks[len(chunks)-1]
			}
		}
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

func breakLongWord(word string, maxW float64, font string, size float64) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(word); i++ {
		next := cur.String() + string(word[i])
		if cur.Len() > 0 && estimateTextWidth(font, size, next) > maxW {
			out = append(out, cur.String())
			cur.Reset()
		}
		cur.WriteByte(word[i])
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func splitAddressLines(addr string, maxW float64, font string, size float64) []string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil
	}
	var out []string
	for _, raw := range strings.Split(addr, "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		out = append(out, wrapText(raw, maxW, font, size)...)
	}
	return out
}
