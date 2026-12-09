I () {
	case $1 in
		(q) echo '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="5.5" fill="none" stroke="var(--q)" stroke-width="1.5" stroke-dasharray="2.2 2"/></svg>' ;;
		(run) echo '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="5.5" fill="none" stroke="var(--run)" stroke-width="1.5"/><path d="M7 3.5a3.5 3.5 0 010 7z" fill="var(--run)"/></svg>' ;;
		(stall) echo '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="6" fill="var(--stall)"/><path d="M7 3.8v3.7" stroke="#fff" stroke-width="1.6" stroke-linecap="round"/><circle cx="7" cy="9.9" r=".95" fill="#fff"/></svg>' ;;
		(stop) echo '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="6" fill="var(--stop)"/><path d="M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/></svg>' ;;
		(done) echo '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="6" fill="var(--done)"/><path d="M4.4 7.2l1.8 1.8 3.5-3.7" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>' ;;
	esac
}
