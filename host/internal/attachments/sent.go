package attachments

// Sent is the files that sessions sent with send_file, for a query of another package: id, session, filename
// and sent_at. Images that a turn lists are not among them.
const Sent = `(SELECT substr(key,6) AS id, json_extract(value,'$.session') AS session, json_extract(value,'$.filename') AS filename,
	json_extract(value,'$.sentAt') AS sent_at FROM module_data WHERE module='` + Module + `' AND key LIKE 'meta/%' AND json_extract(value,'$.inTurn') IS NULL)`

// Known is the condition that the file whose ID is the parameter ?1 is there, sent or listed by a turn.
const Known = "EXISTS(SELECT 1 FROM module_data WHERE module='" + Module + "' AND key='meta/'||?1)"
