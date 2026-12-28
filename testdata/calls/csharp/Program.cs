using System;
using Data;

namespace App;

class Program
{
    private readonly IStore _store;
    private Repo Repo { get; } = new();

    Program(IStore store) { _store = store; Init(); }

    static void Main()
    {
        var p = new Program(new Repo());
        p.Go(null);
        Repo.Create().Save();
        Console.WriteLine("external");
    }

    void Init() { }

    void Go(dynamic d)
    {
        _store.Save();       // through an interface
        Repo.Load(1);        // a property
        Repo.Load("x");      // an overload with as many arguments
        "text".Shout();      // an extension
        this.Init();
        d.Rarely();
        void Local() => Init();
        Local();
    }
}
