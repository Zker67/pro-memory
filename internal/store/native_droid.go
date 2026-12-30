package store

// Every link must describe the same turn inside the same grant. In
// particular a worker's owner identifies a task, never a copied prefix.
const droidSameTurn = `p.host='factory' AND p.subagent=0 AND p.root=native_messages.root
 AND p.message_id=native_messages.message_id AND p.role=native_messages.role
 AND p.branch=native_messages.branch AND p.cwd=native_messages.cwd AND p.body=native_messages.body`

// Most messages have no fork. Only walk the family if the row has a
// verified owner or a matching copy. Include siblings even when their
// parent is missing. UNION bounds traversal if malformed links form a cycle.
// A claim anywhere in the family wins. Among complete pending sources,
// prefer the original and then the earliest surviving copy. StageNativeJobs
// runs this same test again in the transaction that claims a job.
const droidMirror = ` AND (host!='factory' OR status!='pending' OR subagent OR message_id=''
 OR (owner='' AND NOT EXISTS (
   SELECT 1 FROM native_messages p WHERE p.owner<>'' AND p.owner=native_messages.session AND ` + droidSameTurn + `))
 OR NOT EXISTS (
   WITH RECURSIVE family(id,session,owner,status) AS (
     SELECT native_messages.id,native_messages.session,native_messages.owner,native_messages.status
     UNION
     SELECT p.id,p.session,p.owner,p.status FROM family f CROSS JOIN native_messages p
     WHERE f.owner<>'' AND p.session=f.owner AND ` + droidSameTurn + `
     UNION
     SELECT p.id,p.session,p.owner,p.status FROM family f CROSS JOIN native_messages p
     WHERE p.owner<>'' AND p.owner IN (f.session,f.owner) AND ` + droidSameTurn + `
   )
   SELECT 1 FROM family f WHERE f.id<>native_messages.id AND
    (f.status IN ('queued','filtered') OR
      (f.status='pending' AND
       ((f.owner='' AND native_messages.owner<>'') OR
        ((f.owner='')=(native_messages.owner='') AND f.id<native_messages.id))
       AND EXISTS (SELECT 1 FROM native_messages WHERE id=f.id AND ` + nativeDispatchable + `)))
 ))`
