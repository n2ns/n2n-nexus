-- number: the phone number of the installation (phoneNumber in contract/errors.json), '' until it registers one.
ALTER TABLE event_devices ADD COLUMN number TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_event_devices_number ON event_devices(number) WHERE number!='';
-- device: the one phone that the event, or the call at the end of the work, is for. '' is the user on any.
ALTER TABLE user_events ADD COLUMN device TEXT NOT NULL DEFAULT '';
ALTER TABLE call_done ADD COLUMN device TEXT NOT NULL DEFAULT '';
