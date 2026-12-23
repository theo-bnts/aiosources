-- NVD spells "Sample++" as "sample-plus-plus". The vendor name is saved with each
-- entry, so correct it here instead of downloading the whole NVD archive again.
UPDATE aiosources.sw_source_entries SET vendor_norm=replace(vendor_norm,' plus plus','')
WHERE source='nvd' AND split_part(external_id,':',4) LIKE '%-plus-plus%';
