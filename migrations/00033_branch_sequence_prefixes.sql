-- +goose Up
-- Numbers are unique per school, but every branch got the same default prefixes, so a second branch's first
-- invoice/receipt/... collided with the main branch's. Branches other than the main one now carry their code.
UPDATE number_sequences ns
SET prefix = ns.prefix || b.code || '-'
FROM branches b
WHERE ns.branch_id = b.id AND NOT b.is_main
  AND (ns.kind, ns.prefix) IN (('admission','ADM-'),('invoice','INV-'),('receipt','RCT-'),('employee','EMP-'),
       ('certificate','CRT-'),('voucher','VCH-'),('application','APP-'),('credit_note','CN-'));

-- +goose Down
SELECT 1;
