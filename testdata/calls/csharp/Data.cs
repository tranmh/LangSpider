namespace Data
{
    interface IStore { void Save(); }

    abstract class Base
    {
        protected Base(int n) { }
        public void Flush() { }
    }

    partial class Repo : Base, IStore
    {
        public Repo() : base(1) { }
        public static Repo Create() => new Repo();
        public void Save() { Flush(); base.Flush(); }
        public int Load(int id) => id;
        public int Load(string id) => 0;
        public int Load(int id, int n) => Load(id);
    }

    static class Extensions
    {
        public static string Shout(this string s) => s.ToUpper();
    }

    class Odd { public void Rarely() { } }
}
