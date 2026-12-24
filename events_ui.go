package main

var (
	uiError = define(eventDef{Name: "ui.error", Level: "error", Folds: true,
		Meaning: "The page had an uncaught error or unhandled promise rejection; the record has its kind and source place, not its free text",
		Hint:    "Reload the page. If it happens again, download this range and report it.",
		Fields: []fieldDef{
			field("page", "The hash route where the error happened"),
			field("detail?", "More information supplied by the page, cut"),
		}})
	uiRequestFailed = define(eventDef{Name: "ui.request_failed", Level: "warn", Folds: true,
		Meaning: "A call made by the page failed; a call with form values records only a fixed refusal, its code and field names, never the server reason",
		Hint:    "Try the action again. If it keeps failing, check nearby records for the cause.",
		Fields: []fieldDef{
			field("method", "The HTTP method"),
			field("path", "The path of the request, without its query"),
			field("status", "The HTTP status, or 0 when no answer arrived"),
			field("page", "The hash route where the call failed"),
		}})
	uiNotice = define(eventDef{Name: "ui.notice", Level: "warn", Folds: true,
		Meaning: "The page showed an error notice; its fixed visible text is recorded without the notice detail",
		Hint:    "Follow the notice. Check nearby records when it does not explain the cause.",
		Fields: []fieldDef{
			field("page", "The hash route where the notice appeared"),
			field("detail?", "More information supplied by the notice, cut"),
		}})
)
