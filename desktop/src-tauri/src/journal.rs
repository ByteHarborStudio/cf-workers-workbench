use rusqlite::{params, Connection};
use serde::Serialize;
use std::path::Path;

#[derive(Serialize)] pub struct Event {pub id:i64,pub at:String,pub account:String,pub project:String,pub kind:String,pub status:String}

pub struct Journal(Connection);
impl Journal {
    pub fn open(path:&Path)->Result<Self,rusqlite::Error>{
        let c=Connection::open(path)?;
        c.execute_batch("PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=3000; CREATE TABLE IF NOT EXISTS activity(id INTEGER PRIMARY KEY AUTOINCREMENT,at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,account TEXT NOT NULL,project TEXT NOT NULL,kind TEXT NOT NULL,status TEXT NOT NULL);")?;
        Ok(Self(c))
    }
    pub fn record(&self,account:&str,project:&str,kind:&str,status:&str)->Result<(),rusqlite::Error>{self.0.execute("INSERT INTO activity(account,project,kind,status) VALUES (?1,?2,?3,?4)",params![account,project,kind,status])?;Ok(())}
    pub fn list(&self,account:&str)->Result<Vec<Event>,rusqlite::Error>{let mut q=self.0.prepare("SELECT id,at,account,project,kind,status FROM activity WHERE account=?1 ORDER BY id DESC LIMIT 100")?;let rows=q.query_map([account],|r|Ok(Event{id:r.get(0)?,at:r.get(1)?,account:r.get(2)?,project:r.get(3)?,kind:r.get(4)?,status:r.get(5)?}))?;rows.collect()}
}
#[cfg(test)] mod tests{use super::*;#[test]fn account_scoped_journal(){let j=Journal::open(Path::new(":memory:")).unwrap();j.record("a","worker","preflight","blocked").unwrap();j.record("b","other","preflight","blocked").unwrap();let a=j.list("a").unwrap();assert_eq!(a.len(),1);assert_eq!(a[0].project,"worker");assert_eq!(a[0].status,"blocked");assert!(j.list("c").unwrap().is_empty());}}
