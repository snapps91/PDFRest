// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"time"
)

// newPDFRenderer returns a renderer that reuses browser connections from the pool.
func newPDFRenderer(pool *sessionPool, cfg config) pdfRenderer {
	if pool == nil {
		pool = newSessionPool(0)
	}
	return func(ctx context.Context, wsURL, html string, wait time.Duration, options pdfOptions) ([]byte, time.Duration, error) {
		return renderPDF(ctx, pool, cfg, wsURL, html, wait, options)
	}
}

// renderPDF uses a Chrome DevTools websocket to load the supplied HTML, apply
// request-scoped PDF preparation, and stream the printed document back.
func renderPDF(ctx context.Context, pool *sessionPool, cfg config, wsURL, html string, wait time.Duration, options pdfOptions) (pdf []byte, pdfTime time.Duration, err error) {
	session, err := pool.acquire(ctx, wsURL, cfg)
	if err != nil {
		return nil, 0, err
	}
	reusable := false
	defer func() { pool.release(session, reusable && ctx.Err() == nil) }()
	client, sessionID := session.client, session.sessionID
	if !cfg.AllowNetwork {
		if err := client.Call(ctx, sessionID, "Network.enable", nil, nil); err != nil {
			return nil, 0, err
		}
		if err := client.Call(ctx, sessionID, "Network.setBlockedURLs", map[string]any{"urls": []string{"http:*", "https:*", "ws:*", "wss:*", "ftp:*", "file:*"}}, nil); err != nil {
			return nil, 0, err
		}
	}
	if !cfg.AllowScripts {
		if err := client.Call(ctx, sessionID, "Emulation.setScriptExecutionDisabled", map[string]any{"value": true}, nil); err != nil {
			return nil, 0, err
		}
	}
	var frameTree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if err := client.Call(ctx, sessionID, "Page.getFrameTree", nil, &frameTree); err != nil {
		return nil, 0, err
	}
	if frameTree.FrameTree.Frame.ID == "" {
		return nil, 0, errors.New("missing frame id")
	}

	if err := client.Call(ctx, sessionID, "Page.setDocumentContent", map[string]any{
		"frameId": frameTree.FrameTree.Frame.ID,
		"html":    html,
	}, nil); err != nil {
		return nil, 0, err
	}

	if err := waitForBody(ctx, client, sessionID); err != nil {
		return nil, 0, err
	}
	if options.WaitForFonts != nil && *options.WaitForFonts {
		if err := waitForFonts(ctx, client, sessionID); err != nil {
			return nil, 0, err
		}
	}
	if err := sleepWithContext(ctx, wait); err != nil {
		return nil, 0, err
	}
	if options.OmitBackground != nil && *options.OmitBackground {
		if err := setTransparentBackground(ctx, client, sessionID); err != nil {
			return nil, 0, err
		}
	}

	params := buildPrintToPDFParams(options)

	var result struct {
		Data   string `json:"data"`
		Stream string `json:"stream"`
	}
	startPDF := time.Now()
	if err := client.Call(ctx, sessionID, "Page.printToPDF", params, &result); err != nil {
		return nil, time.Since(startPDF), err
	}
	pdfTime = time.Since(startPDF)

	if result.Stream != "" {
		pdf, err = readPDFStream(ctx, client, sessionID, result.Stream, cfg.MaxPDFBytes)
		if err != nil {
			return nil, pdfTime, err
		}
		reusable = true
		return pdf, pdfTime, nil
	}

	if result.Data == "" {
		return nil, pdfTime, errors.New("missing pdf data")
	}
	pdf, err = decodePDF(result.Data, cfg.MaxPDFBytes)
	if err != nil {
		return nil, pdfTime, err
	}

	reusable = true
	return pdf, pdfTime, nil
}

type printToPDFParams struct {
	Landscape               *bool    `json:"landscape,omitempty"`
	DisplayHeaderFooter     *bool    `json:"displayHeaderFooter,omitempty"`
	PrintBackground         *bool    `json:"printBackground,omitempty"`
	Scale                   *float64 `json:"scale,omitempty"`
	PaperWidth              *float64 `json:"paperWidth,omitempty"`
	PaperHeight             *float64 `json:"paperHeight,omitempty"`
	MarginTop               *float64 `json:"marginTop,omitempty"`
	MarginBottom            *float64 `json:"marginBottom,omitempty"`
	MarginLeft              *float64 `json:"marginLeft,omitempty"`
	MarginRight             *float64 `json:"marginRight,omitempty"`
	PageRanges              string   `json:"pageRanges,omitempty"`
	HeaderTemplate          string   `json:"headerTemplate,omitempty"`
	FooterTemplate          string   `json:"footerTemplate,omitempty"`
	PreferCSSPageSize       *bool    `json:"preferCSSPageSize,omitempty"`
	TransferMode            string   `json:"transferMode,omitempty"`
	GenerateTaggedPDF       *bool    `json:"generateTaggedPDF,omitempty"`
	GenerateDocumentOutline *bool    `json:"generateDocumentOutline,omitempty"`
}

func buildPrintToPDFParams(options pdfOptions) printToPDFParams {
	printBackground := options.PrintBackground
	if printBackground == nil {
		printBackground = boolPtr(true)
	}
	return printToPDFParams{
		Landscape:               options.Landscape,
		DisplayHeaderFooter:     options.DisplayHeaderFooter,
		PrintBackground:         printBackground,
		Scale:                   options.Scale,
		PaperWidth:              options.PaperWidth,
		PaperHeight:             options.PaperHeight,
		MarginTop:               options.MarginTop,
		MarginBottom:            options.MarginBottom,
		MarginLeft:              options.MarginLeft,
		MarginRight:             options.MarginRight,
		PageRanges:              options.PageRanges,
		HeaderTemplate:          options.HeaderTemplate,
		FooterTemplate:          options.FooterTemplate,
		PreferCSSPageSize:       options.PreferCSSPageSize,
		TransferMode:            "ReturnAsStream",
		GenerateTaggedPDF:       options.GenerateTaggedPDF,
		GenerateDocumentOutline: options.GenerateDocumentOutline,
	}
}

func waitForFonts(ctx context.Context, client *cdpClient, sessionID string) error {
	var result struct {
		ExceptionDetails any `json:"exceptionDetails"`
	}
	if err := client.Call(ctx, sessionID, "Runtime.evaluate", map[string]any{
		"expression":    "document.fonts ? document.fonts.ready : Promise.resolve()",
		"awaitPromise":  true,
		"returnByValue": true,
	}, &result); err != nil {
		return err
	}
	if result.ExceptionDetails != nil {
		return errors.New("waiting for document fonts failed")
	}
	return nil
}

func setTransparentBackground(ctx context.Context, client *cdpClient, sessionID string) error {
	return client.Call(ctx, sessionID, "Emulation.setDefaultBackgroundColorOverride", map[string]any{
		"color": map[string]any{
			"r": 0,
			"g": 0,
			"b": 0,
			"a": 0,
		},
	}, nil)
}

func boolPtr(value bool) *bool {
	return &value
}

func sleepWithContext(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var errPDFLimit = errors.New("PDF exceeds output limit")

func decodePDF(data string, remaining int) ([]byte, error) {
	if len(data) > base64.StdEncoding.EncodedLen(remaining) {
		return nil, errPDFLimit
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if len(b) > remaining {
		return nil, errPDFLimit
	}
	return b, err
}

func readPDFStream(ctx context.Context, client *cdpClient, sessionID, stream string, limit int) (pdf []byte, err error) {
	if stream == "" {
		return nil, errors.New("missing pdf stream handle")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		closeErr := client.Call(cleanup, sessionID, "IO.close", map[string]any{"handle": stream}, nil)
		if err == nil && closeErr != nil {
			pdf = nil
			err = closeErr
		}
	}()
	var buf bytes.Buffer
	for {
		var chunk struct {
			Data          string `json:"data"`
			Base64Encoded bool   `json:"base64Encoded"`
			EOF           bool   `json:"eof"`
		}
		remaining := limit - buf.Len()
		if err := client.Call(ctx, sessionID, "IO.read", map[string]any{"handle": stream, "size": min(256<<10, remaining+1)}, &chunk); err != nil {
			return nil, err
		}
		if chunk.Base64Encoded {
			decoded, err := decodePDF(chunk.Data, remaining)
			if err != nil {
				return nil, err
			}
			buf.Write(decoded)
		} else {
			if len(chunk.Data) > remaining {
				return nil, errPDFLimit
			}
			buf.WriteString(chunk.Data)
		}
		if chunk.EOF {
			return buf.Bytes(), nil
		}
		if chunk.Data == "" {
			return nil, errors.New("empty CDP stream chunk")
		}
	}
}
